// Copyright (c) 2026 Hung-Te Lin (piaip) <hungte@gmail.com>
// SPDX-License-Identifier: MIT

package daemon

import (
	"bytes"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"pttbbs/person/client"
	"pttbbs/person/legacyslots"
	"pttbbs/person/store"
	"pttbbs/svcstats"
)

// A record of fakeAccounts: userid (16 bytes), firstlogin, person_id,
// userlevel, u_2fa, password (16 bytes), lasthost (16 bytes), money.
const fakeSize = 100 // email at 68

func fakeRec(userid string, firstlogin uint32) []byte {
	rec := make([]byte, fakeSize)
	copy(rec, userid)
	binary.LittleEndian.PutUint32(rec[16:], firstlogin)
	binary.LittleEndian.PutUint32(rec[24:], 1) // PERM_BASIC
	copy(rec[29:], "pw-"+userid)
	return rec
}

func fakeParse(rec []byte) Fields {
	f := fakeParse1(rec)
	f.Counters.Money = int64(f.Money)
	return f
}

func fakeParse1(rec []byte) Fields {
	id := rec[:16]
	if i := bytes.IndexByte(id, 0); i >= 0 {
		id = id[:i]
	}
	return Fields{UserID: string(id), Firstlogin: binary.LittleEndian.Uint32(rec[16:]),
		PersonID: binary.LittleEndian.Uint32(rec[20:]), Userlevel: binary.LittleEndian.Uint32(rec[24:]),
		TwoFA: rec[28], PasswordFP: string(bytes.TrimRight(rec[29:45], "\x00")),
		LastHost:     string(bytes.TrimRight(rec[45:61], "\x00")),
		Money:        int32(binary.LittleEndian.Uint32(rec[61:])),
		Registration: store.Registration{Email: bytes.TrimRight(rec[68:], "\x00")}}
}

func fakeRecEmail(userid string, firstlogin uint32, email string) []byte {
	rec := fakeRec(userid, firstlogin)
	copy(rec[68:], email)
	return rec
}

type fakeAccounts struct {
	mu           sync.Mutex
	slots        [][]byte // .PASSWDS of an older site: slot uid is slots[uid-1]
	noPasswds    bool     // no .PASSWDS at all
	recs         map[uint32][]byte
	capacity     int
	fail         bool
	totp         map[string]bool // has 2FA; the code is 123456
	attempts     []string
	counters     map[uint32]store.Counters // the last SetCounters
	reg          map[uint32]store.Registration
	role         uint32 // the last SetRole
	notAuthority bool   // person_svc 0
	shm          map[uint32]bool
	shmSeen      map[uint32]bool // put or removed since ShmMake
	shmReady     bool
	shmRemoved   []uint32
	shmRenamed   string
	shmCapacity  int
	settings     map[uint32]store.Settings
	onFill       func() // called by ShmFill, as if during the scan
	extra        map[uint32]store.Extra
	reads        int
}

func (f *fakeAccounts) CheckPassword(rec, pw []byte) bool {
	return string(pw) == string(bytes.TrimRight(rec[29:45], "\x00"))
}
func (f *fakeAccounts) LoadTOTP(userid string) (*store.TOTP, bool) {
	if !f.totp[userid] {
		return nil, false
	}
	return &store.TOTP{Secret: "SECRET", Backup: []store.BackupCode{{Code: "87654321"}}}, true
}
func (f *fakeAccounts) SaveTOTP(userid string, t *store.TOTP) error {
	if f.totp == nil {
		f.totp = map[string]bool{}
	}
	f.totp[userid] = t != nil
	return nil
}
func (f *fakeAccounts) CheckTOTP(secret string, code []byte) bool {
	return secret != "" && string(code) == "123456"
}
func (f *fakeAccounts) SetCounters(id uint32, c *store.Counters) error {
	f.counters = map[uint32]store.Counters{id: *c}
	return f.SetMoney(id, int32(c.Money))
}

func (f *fakeAccounts) SetRegistration(id uint32, r *store.Registration) error {
	if f.reg == nil {
		f.reg = map[uint32]store.Registration{}
	}
	f.reg[id] = *r
	return nil
}

func (f *fakeAccounts) SetSettings(id uint32, st *store.Settings, x *store.Extra) error {
	if f.settings == nil {
		f.settings, f.extra = map[uint32]store.Settings{}, map[uint32]store.Extra{}
	}
	f.settings[id], f.extra[id] = *st, *x
	return nil
}

func (f *fakeAccounts) Authority() bool { return !f.notAuthority }

func (f *fakeAccounts) Capacity() int { return f.capacity }
func (f *fakeAccounts) Count() int    { return len(f.recs) }

func (f *fakeAccounts) ShmMake(capacity int) error {
	f.shmCapacity = capacity
	if f.shm == nil {
		f.shm = map[uint32]bool{}
	}
	f.shmSeen = map[uint32]bool{}
	return nil
}
func (f *fakeAccounts) ShmPut(rec []byte) error {
	if f.shm != nil {
		id := fakeParse(rec).PersonID
		f.shm[id] = true
		if f.shmSeen != nil {
			f.shmSeen[id] = true
		}
	}
	return nil
}
func (f *fakeAccounts) ShmFill(rec []byte) error {
	if f.onFill != nil {
		f.onFill()
	}
	if f.shmSeen[fakeParse(rec).PersonID] {
		return nil
	}
	if len(f.shm) >= f.shmCapacity {
		return errors.New("person SHM full")
	}
	return f.ShmPut(rec)
}
func (f *fakeAccounts) ShmReady()  { f.shmReady = true }
func (f *fakeAccounts) ShmRetire() { f.shm, f.shmReady = nil, false }
func (f *fakeAccounts) ShmRemove(id uint32) {
	f.shmRemoved = append(f.shmRemoved, id)
	delete(f.recs, id) // as person.db drops its record
	delete(f.shm, id)
	if f.shmSeen != nil {
		f.shmSeen[id] = true
	}
}
func (f *fakeAccounts) ShmPrune() int {
	n := 0
	for id := range f.shm {
		if !f.shmSeen[id] {
			delete(f.shm, id)
			n++
		}
	}
	f.shmSeen = nil
	return n
}
func (f *fakeAccounts) ShmRename(id uint32, to string) { f.shmRenamed = to }

func (f *fakeAccounts) SetRole(id uint32, role uint32) error {
	f.role = role
	return nil
}

func (f *fakeAccounts) SetUserID(id uint32, userid string) error {
	clear(f.recs[id][:16])
	copy(f.recs[id][:16], userid)
	f.shmRenamed = userid // as the real one puts it into the person SHM
	return nil
}

func (f *fakeAccounts) SetTwoFA(id uint32, mode uint8) error {
	f.recs[id][28] = mode
	return nil
}

func (f *fakeAccounts) SetUserlevel(id uint32, level uint32) error {
	binary.LittleEndian.PutUint32(f.recs[id][24:], level)
	return nil
}

func (f *fakeAccounts) SetMoney(id uint32, m int32) error {
	binary.LittleEndian.PutUint32(f.recs[id][61:], uint32(m))
	return nil
}
func (f *fakeAccounts) SetPassword(id uint32, hashes []byte) error {
	r := f.recs[id]
	clear(r[29:45])
	copy(r[29:45], hashes) // the fake keeps the password as its hash
	return nil
}
func (f *fakeAccounts) LogAttempt(userid string, ok bool, host string) {
	f.attempts = append(f.attempts, fmt.Sprintf("%s %v %s", userid, ok, host))
}

func newFake(n int) *fakeAccounts {
	f := &fakeAccounts{slots: make([][]byte, n), recs: map[uint32][]byte{}, capacity: n}
	for i := range f.slots {
		f.slots[i] = make([]byte, fakeSize)
	}
	return f
}

func (f *fakeAccounts) Register(id uint32, rec []byte) error {
	if f.fail {
		return errors.New("disk full")
	}
	return f.Import(id, rec)
}

func (f *fakeAccounts) Import(id uint32, rec []byte) error {
	r := append([]byte(nil), rec...)
	binary.LittleEndian.PutUint32(r[20:], id)
	f.recs[id] = r
	return f.ShmPut(r)
}

func (f *fakeAccounts) Read(id uint32) ([]byte, error) {
	f.mu.Lock()
	f.reads++
	f.mu.Unlock()
	r, ok := f.recs[id]
	if !ok {
		return nil, store.ErrNotFound
	}
	return append([]byte(nil), r...), nil
}

func (f *fakeAccounts) ids() []uint32 {
	var ids []uint32
	for id := range f.recs {
		ids = append(ids, id)
	}
	slices.Sort(ids)
	return ids
}

// Scan reads a snapshot, as a Pebble iterator does.
func (f *fakeAccounts) Scan(fn func(uint32, []byte) error) error {
	snap := map[uint32][]byte{}
	for id, r := range f.recs {
		snap[id] = append([]byte(nil), r...)
	}
	for _, id := range f.ids() {
		if err := fn(id, snap[id]); err != nil {
			return err
		}
	}
	return nil
}

func (f *fakeAccounts) List(from uint32, fn func(uint32, []byte) bool) error {
	for _, id := range f.ids() {
		if id >= from && !fn(id, append([]byte(nil), f.recs[id]...)) {
			break
		}
	}
	return nil
}

func (f *fakeAccounts) ScanDisk(fn func(int, []byte) error) error {
	if f.noPasswds {
		return fmt.Errorf(".PASSWDS: %w", os.ErrNotExist)
	}
	for i, r := range f.slots {
		if r[0] == 0 {
			continue
		}
		if err := fn(i+1, append([]byte(nil), r...)); err != nil {
			return err
		}
	}
	return nil
}

func (f *fakeAccounts) clear(uid int) { f.slots[uid-1] = make([]byte, fakeSize) }

func newServer(t *testing.T, n int) (*Server, *fakeAccounts, *store.Store) {
	t.Helper()
	dir := t.TempDir()
	st, err := store.Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { st.Close() })
	sess, err := store.OpenSessions(dir)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { sess.Close() })
	f := newFake(n)
	s := NewServer(st, sess, f, fakeSize, fakeParse)
	s.LegacySlots = filepath.Join(dir, "legacy_slots")
	return s, f, st
}

func TestImportOnce(t *testing.T) {
	s, f, st := newServer(t, 5)
	f.slots[0] = fakeRec("young", 300)
	f.slots[2] = fakeRec("old", 100)
	f.slots[3] = fakeRec("mid", 200)
	if err := s.Import(); err != nil {
		t.Fatal(err)
	}
	tb, err := legacyslots.Load(s.LegacySlots)
	if err != nil || tb.Len() != 4 {
		t.Fatalf("table %v %v", tb, err)
	}
	// Oldest first; the table tells what each slot held.
	for uid, want := range map[int]uint32{3: 1, 4: 2, 1: 3} {
		fl := fakeParse(f.slots[uid-1]).Firstlogin
		if id, ok := tb.Person(uid, fl); !ok || id != want {
			t.Errorf("slot %d: person %d, want %d", uid, id, want)
		}
		if got := fakeParse(f.recs[want]).PersonID; got != want {
			t.Errorf("record of #%d: person %d", want, got)
		}
	}
	if _, ok := tb.Person(2, 0); ok {
		t.Error("empty slot")
	}
	if fakeParse(f.slots[2]).PersonID != 0 {
		t.Fatal(".PASSWDS written")
	}
	// Once only: .PASSWDS is not read again.
	f.slots[1] = fakeRec("later", 400)
	if err := s.Import(); err != nil {
		t.Fatal(err)
	}
	if id, _ := st.ByName("later"); id != 0 {
		t.Fatal("imported again")
	}
}

func TestImportAgainAfterCrash(t *testing.T) {
	s, f, st := newServer(t, 2)
	f.slots[0] = fakeRec("a", 1)
	f.slots[1] = fakeRec("b", 2)
	// An earlier run made a's person, then stopped.
	p, err := st.CreateAccount("a", 1, nil)
	if err != nil {
		t.Fatal(err)
	}
	if err := s.Import(); err != nil {
		t.Fatal(err)
	}
	tb, _ := legacyslots.Load(s.LegacySlots)
	if id, _ := tb.Person(1, 1); id != p.ID {
		t.Fatalf("a is #%d, want #%d", id, p.ID)
	}
	if id, _ := tb.Person(2, 2); id != p.ID+1 || f.recs[p.ID+1] == nil {
		t.Fatalf("b is #%d", id)
	}
}

func TestImportNewSite(t *testing.T) {
	s, _, st := newServer(t, 2)
	if err := s.Import(); err != nil {
		t.Fatal(err)
	}
	if ok, _ := st.Imported(); !ok {
		t.Fatal("not marked")
	}
	if tb, err := legacyslots.LoadIfAny(s.LegacySlots); tb != nil || err != nil {
		t.Fatalf("table of no slots %v %v", tb, err)
	}
}

func TestImportNoPasswds(t *testing.T) {
	s, f, st := newServer(t, 2)
	f.noPasswds = true
	if _, err := st.CreateAccount("kept", 1, nil); err != nil {
		t.Fatal(err)
	}
	// Persons but no .PASSWDS: not imported, unless forced.
	if err := s.Import(); err == nil {
		t.Fatal("imported without .PASSWDS")
	}
	if ok, _ := st.Imported(); ok {
		t.Fatal("marked")
	}
	s.ImportForce = true
	if err := s.Import(); err != nil {
		t.Fatal(err)
	}
	if ok, _ := st.Imported(); !ok {
		t.Fatal("not marked")
	}
	// An empty person.db is a new site.
	s2, f2, st2 := newServer(t, 2)
	f2.noPasswds = true
	if err := s2.Import(); err != nil {
		t.Fatal(err)
	}
	if ok, _ := st2.Imported(); !ok {
		t.Fatal("new site not marked")
	}
}

func TestImportProblems(t *testing.T) {
	s, f, st := newServer(t, 3)
	f.slots[0] = fakeRec("a", 1)
	f.slots[1] = fakeRec("b", 2)
	// "b" is another's already.
	if _, err := st.CreateAccount("b", 9, nil); err != nil {
		t.Fatal(err)
	}
	if err := s.Import(); err == nil {
		t.Fatal("no error")
	}
	if ok, _ := st.Imported(); ok {
		t.Fatal("marked with problems")
	}
	if b, err := os.ReadFile(s.LegacySlots + ".problems"); err != nil || !bytes.Contains(b, []byte("slot 2 b")) {
		t.Fatalf("problems %q %v", b, err)
	}
	if tb, _ := legacyslots.LoadIfAny(s.LegacySlots); tb != nil {
		t.Fatal("table written")
	}
	s.ImportForce = true
	if err := s.Import(); err != nil {
		t.Fatal(err)
	}
	tb, _ := legacyslots.Load(s.LegacySlots)
	if id, ok := tb.Person(1, 1); !ok || id != 2 {
		t.Fatalf("a is #%d", id)
	}
}

func TestRegisterPurgeRename(t *testing.T) {
	s, f, st := newServer(t, 2)
	if err := s.BuildShm(); err != nil {
		t.Fatal(err)
	}
	id, err := s.Register(fakeRec("Neo", 500), "")
	if err != nil || id != 1 {
		t.Fatalf("register %d %v", id, err)
	}
	if fakeParse(f.recs[1]).PersonID != 1 {
		t.Fatal("person id not written")
	}
	if _, err := s.Register(fakeRec("neo", 600), ""); !errors.Is(err, store.ErrNameTaken) {
		t.Fatalf("same name: %v", err)
	}
	if _, err := s.Register(fakeRec("trin", 600), ""); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Register(fakeRec("morph", 700), ""); !errors.Is(err, errTooManyUsers) {
		t.Fatalf("full: %v", err)
	}

	if _, err := s.Rename(1, "neo", "trin", store.RenameOptions{}); !errors.Is(err, store.ErrNameTaken) {
		t.Fatalf("rename to taken: %v", err)
	}
	if _, err := s.Rename(1, "smith", "x", store.RenameOptions{}); !errors.Is(err, store.ErrNotFound) {
		t.Fatalf("rename wrong name: %v", err)
	}
	if got, err := s.Rename(1, "neo", "TheOne", store.RenameOptions{}); err != nil || got != 1 {
		t.Fatalf("rename %d %v", got, err)
	}
	if fakeParse(f.recs[1]).UserID != "TheOne" {
		t.Fatal("record not renamed")
	}

	ar, err := s.Purge(1, "theone", nil)
	if err != nil {
		t.Fatal(err)
	}
	var a Archive
	if err := json.Unmarshal(ar, &a); err != nil || a.Person.ID != 1 || fakeParse(a.Userec).UserID != "TheOne" {
		t.Fatalf("archive %s %v", ar, err)
	}
	if id, _ := st.ByName("theone"); id != 0 {
		t.Fatal("name kept")
	}
	// Its names are never given again.
	for _, name := range []string{"neo", "TheOne"} {
		if _, err := s.Register(fakeRec(name, 900), ""); !errors.Is(err, store.ErrNameTaken) {
			t.Fatalf("name %s of a deleted account: %v", name, err)
		}
	}
	if p, _ := st.Get(1); p.Deletion != nil {
		t.Fatalf("deletion not told: %+v", p.Deletion)
	}
	// There is room again.
	if id, err := s.Register(fakeRec("smith", 900), ""); err != nil || id != 3 {
		t.Fatalf("register again %d %v", id, err)
	}
	if _, err := s.Purge(3, "smith", &store.Deletion{Kind: "KILL", By: 2, Reason: store.Text("why")}); err != nil {
		t.Fatal(err)
	}
	if p, _ := st.Get(3); p.Deletion == nil || p.Deletion.Kind != "KILL" || p.Deletion.By != 2 {
		t.Fatalf("deletion %+v", p.Deletion)
	}

	// Accounts are named by person ID: a purged one is gone.
	if _, err := s.Purge(1, "theone", nil); !errors.Is(err, store.ErrNotFound) {
		t.Fatalf("purge again: %v", err)
	}

	// A failed write spends the ID and deletes its person.
	f.fail = true
	if _, err := s.Register(fakeRec("late", 800), ""); err == nil {
		t.Fatal("no error")
	}
	if id, _ := st.ByName("late"); id != 0 {
		t.Fatal("failed account kept its name")
	}
}

func TestClient(t *testing.T) {
	s, f, _ := newServer(t, 2)
	f.slots[0] = fakeRec("Alice", 100)
	s.Import()
	sock := filepath.Join(t.TempDir(), "person.sock")
	if err := s.Listen(sock); err != nil {
		t.Fatal(err)
	}
	go s.Serve()
	defer s.Stop()
	c := client.New(sock)

	if id, _ := c.ByName("alice"); id != 1 {
		t.Fatalf("by name %d", id)
	}
	if rec, err := c.Call("GET_ACCOUNT 1\n", nil); err != nil || fakeParse(rec).UserID != "Alice" {
		t.Fatalf("get account %q %v", rec, err)
	}
	if _, err := c.Call("GET_ACCOUNT 2\n", nil); err != client.ErrNotFound {
		t.Fatalf("get account of none: %v", err)
	}
	if out, err := c.Call("LIST_ACCOUNTS 1 10\n", nil); err != nil || len(out) != 4+fakeSize ||
		binary.LittleEndian.Uint32(out) != 1 || fakeParse(out[4:]).UserID != "Alice" {
		t.Fatalf("list accounts %d %v", len(out), err)
	}
	if out, err := c.Call("LIST_ACCOUNTS 2 10\n", nil); err != nil || len(out) != 0 {
		t.Fatalf("list accounts after %d %v", len(out), err)
	}
	p, err := c.Person(1)
	if err != nil || p.Name != "Alice" || p.Deleted != 0 || p.Firstlogin != 100 {
		t.Fatalf("person %+v %v", p, err)
	}
	a1, _ := c.Anonymous("some nick")
	a2, _ := c.Anonymous("some nick")
	l, _ := c.Legacy("old")
	if a1 != 2 || a2 != 2 || l != 3 {
		t.Fatalf("anonymous %d %d legacy %d", a1, a2, l)
	}
}

func TestRequestOnce(t *testing.T) {
	s, _, _ := newServer(t, 1)
	var runs int
	var mu sync.Mutex
	release := make(chan struct{})
	fn := func() (string, error) {
		mu.Lock()
		runs++
		mu.Unlock()
		<-release
		return "1 2", nil
	}
	var wg sync.WaitGroup
	outs := make([]bytes.Buffer, 3)
	for i := range outs {
		wg.Add(1)
		go func() {
			defer wg.Done()
			s.once(&outs[i], "ADD_MONEY", "r1", insufficient, fn)
		}()
	}
	// A retry while the first still runs waits for its answer.
	for {
		s.requests.mu.Lock()
		n := len(s.requests.seen)
		s.requests.mu.Unlock()
		if n == 1 {
			break
		}
	}
	close(release)
	wg.Wait()
	if runs != 1 {
		t.Fatalf("ran %d times", runs)
	}
	for i := range outs {
		if got := outs[i].String(); got != "OK 3\n1 2" {
			t.Errorf("reply %d: %q", i, got)
		}
	}
	// Another command with the same request_id is another request.
	var out bytes.Buffer
	s.once(&out, "TRANSFER", "r1", insufficient, func() (string, error) { return "x", nil })
	if out.String() != "OK 1\nx" {
		t.Fatalf("other command: %q", out.String())
	}
}

func TestBuildShmWhileChanged(t *testing.T) {
	s, f, _ := newServer(t, 5)
	for _, n := range []string{"a", "b", "c"} {
		if _, err := s.Register(fakeRec(n, 100), ""); err != nil {
			t.Fatal(err)
		}
	}
	f.shm = map[uint32]bool{1: true, 2: true, 3: true, 9: true} // 9: gone
	once := false
	f.onFill = func() {
		if once {
			return
		}
		once = true
		// During the scan: one registers, one is purged.
		if _, err := s.Register(fakeRec("d", 200), ""); err != nil {
			t.Fatal(err)
		}
		if _, err := s.Purge(3, "c", nil); err != nil {
			t.Fatal(err)
		}
	}
	if err := s.BuildShm(); err != nil {
		t.Fatal(err)
	}
	want := map[uint32]bool{1: true, 2: true, 4: true}
	if fmt.Sprint(f.shm) != fmt.Sprint(want) {
		t.Fatalf("SHM %v, want %v", f.shm, want)
	}
}

func TestShmTooSmall(t *testing.T) {
	s, f, _ := newServer(t, 2)
	f.slots[0], f.slots[1] = fakeRec("a", 1), fakeRec("b", 2)
	s.Import()
	s.ShmCapacity = 1
	if err := s.BuildShm(); !errors.Is(err, errShmTooSmall) {
		t.Fatalf("too small: %v", err)
	}
	var stopped string
	s.Fatalf = func(format string, v ...any) { stopped = fmt.Sprintf(format, v...) }
	s.buildShm()
	if !strings.Contains(stopped, "shm-capacity") {
		t.Fatalf("not stopped: %q", stopped)
	}
	s.ShmCapacity = 3
	if err := s.BuildShm(); err != nil || len(f.shm) != 2 {
		t.Fatalf("raised: %v %v", err, f.shm)
	}
}

func TestWatchAuthorityBuildsShmSynchronously(t *testing.T) {
	s, f, _ := newServer(t, 2)
	if _, err := s.Register(fakeRec("a", 1), ""); err != nil {
		t.Fatal(err)
	}
	f.shm = nil
	f.shmReady = false
	s.WatchAuthority(time.Hour)
	if !f.shmReady || len(f.shm) != 1 || !f.shm[1] {
		t.Fatalf("WatchAuthority returned before SHM ready: ready=%v shm=%v", f.shmReady, f.shm)
	}
}

func TestEmails(t *testing.T) {
	s, f, st := newServer(t, 3)
	// Kept before: the first keeps a shared email, nobody new may take it.
	f.slots[0] = fakeRecEmail("old1", 1, "Shared@Example.com")
	f.slots[1] = fakeRecEmail("old2", 2, "shared@example.com")
	f.slots[2] = fakeRecEmail("old3", 3, "x")
	if err := s.Import(); err != nil {
		t.Fatal(err)
	}
	if err := s.BackfillEmails(); err != nil {
		t.Fatal(err)
	}
	if owner, found, _ := st.EmailOwner("SHARED@example.com"); !found || owner != 1 {
		t.Fatalf("backfill owner %d %v", owner, found)
	}
	if e, _ := st.Emails(2); len(e) != 1 {
		t.Fatalf("old2 emails %v", e)
	}
	if err := st.EmailAvailable("shared@example.com", 2); err != nil {
		t.Fatalf("old2 keeps its email: %v", err)
	}

	// Registering takes the email at once.
	if _, err := s.Register(fakeRecEmail("neo", 10, "shared@example.com"), ""); !errors.Is(err, store.ErrEmailTaken) {
		t.Fatalf("taken: %v", err)
	}
	if id, _ := st.ByName("neo"); id != 0 {
		t.Fatal("refused account kept")
	}
	id, err := s.Register(fakeRecEmail("neo", 10, "n.e.o+bbs@googlemail.com"), "")
	if err != nil {
		t.Fatal(err)
	}
	if err := st.EmailAvailable("NEO@gmail.com", 0); !errors.Is(err, store.ErrEmailTaken) {
		t.Fatalf("gmail alias: %v", err)
	}

	// Verified changes are recorded; unverified ones are not.
	set := func(email string, verified bool) error {
		e := store.Text(email)
		_, _, err := s.ChangeRegistration(id, &store.RegistrationChange{Email: &e, EmailVerified: verified}, "test")
		return err
	}
	if err := set("typed@example.com", false); err != nil {
		t.Fatal(err)
	}
	if _, found, _ := st.EmailOwner("typed@example.com"); found {
		t.Fatal("unverified email recorded")
	}
	if err := set("shared@example.com", true); !errors.Is(err, store.ErrEmailTaken) {
		t.Fatalf("another's email: %v", err)
	}
	if err := set("new@example.com", true); err != nil {
		t.Fatal(err)
	}
	// Back to its own old one.
	if err := set("neo@gmail.com", true); err != nil {
		t.Fatalf("own old email: %v", err)
	}
	if e, _ := st.Emails(id); len(e) != 2 {
		t.Fatalf("emails %v", e)
	}

	// Blocked (banemail), and those of deleted accounts.
	if n, _ := st.BlockEmails([]string{"bad@example.com", "new@example.com"}); n != 1 {
		t.Fatalf("blocked %d", n)
	}
	if err := st.EmailAvailable("bad@example.com", id); !errors.Is(err, store.ErrEmailBlocked) {
		t.Fatalf("blocked: %v", err)
	}
	if _, err := s.Purge(id, "neo", nil); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Register(fakeRecEmail("smith", 20, "new@example.com"), ""); !errors.Is(err, store.ErrEmailBlocked) {
		t.Fatalf("email of a deleted account: %v", err)
	}
}

// regmaild's emaildb and verifydb are imported by the account they were of
// (by firstlogin when told); contact emails lost ("x") are given back.
func TestRegmaildImportAndRestore(t *testing.T) {
	s, f, st := newServer(t, 3)
	f.slots[0] = fakeRecEmail("old1", 1, "x")
	f.slots[1] = fakeRecEmail("old2", 2, "x")
	f.slots[2] = fakeRecEmail("old3", 3, "o3@x.org")
	if err := s.Import(); err != nil {
		t.Fatal(err)
	}
	out, err := s.ImportRegmaild([]byte("E old1 o1@x.org\nE ghost g@x.org\n" +
		"V old2 2 1 50 o2@x.org\nV old2 99 1 60 wrong@x.org\nV old3 3 2 70 886900000000\nbad\n"))
	if err != nil || out != "emails 1 verifications 2 existing 0 unknown 2 bad 1\n" {
		t.Fatalf("import %q %v", out, err)
	}
	if out2, err := s.ImportRegmaild([]byte("E old1 o1@x.org\nV old2 2 1 50 o2@x.org\n")); err != nil ||
		out2 != "emails 0 verifications 0 existing 2 unknown 0 bad 0\n" {
		t.Fatalf("reimport %q %v", out2, err)
	}
	// Of accounts gone before the upgrade: free.
	for _, e := range []string{"g@x.org", "wrong@x.org"} {
		if _, found, _ := st.EmailOwner(e); found {
			t.Fatalf("%s of nobody kept", e)
		}
	}
	if vs, _ := st.Verifications(3); len(vs) != 1 || vs[0].Method != store.MethodSMS || vs[0].Time != 70 {
		t.Fatalf("old3 verifications %+v", vs)
	}

	no, _ := s.NoEmail()
	if string(no) != "1 old1 1\n2 old2 2\n" {
		t.Fatalf("no email %q", no)
	}
	if out, _ := s.RestoreEmails([]byte("1 -\n2 -\n3 -\n"), true); out != "restored 2 none 0 taken 0 skipped 1\n" {
		t.Fatalf("dry %q", out)
	}
	if no2, _ := s.NoEmail(); string(no2) != string(no) {
		t.Fatal("dry run changed")
	}
	if out, _ := s.RestoreEmails([]byte("1 -\n2 -\n3 -\n"), false); out != "restored 2 none 0 taken 0 skipped 1\n" {
		t.Fatalf("restore %q", out)
	}
	for id, want := range map[uint32]string{1: "o1@x.org", 2: "o2@x.org"} {
		if got := string(f.reg[id].Email); got != want {
			t.Fatalf("#%d email %q", id, got)
		}
	}
	// From old records: never over an email, nor another's.
	if out, _ := s.RestoreEmails([]byte("3 other@x.org\n"), false); out != "restored 0 none 0 taken 0 skipped 1\n" {
		t.Fatalf("over one %q", out)
	}
	if out, _ := s.RestoreEmails([]byte("2 o1@x.org\n"), true); out != "restored 0 none 0 taken 1 skipped 0\n" {
		t.Fatalf("over one %q", out)
	}
}

func TestNoDuplicateReads(t *testing.T) {
	s, f, _ := newServer(t, 0)
	s.JWTKey = []byte("test-key")
	s.Issuer = "test"
	parses := 0
	s.parse = func(rec []byte) Fields {
		parses++
		return fakeParse(rec)
	}
	s.MatchID = func(rec []byte, id uint32) bool {
		return len(rec) == fakeSize && rec[0] != 0 && binary.LittleEndian.Uint32(rec[20:]) == id
	}
	if _, err := s.Register(fakeRec("alice", 100), "1.2.3.4"); err != nil {
		t.Fatal(err)
	}

	f.reads, parses = 0, 0
	if _, err := s.Account(1); err != nil || f.reads != 1 || parses != 0 {
		t.Fatalf("Account: err=%v reads=%d parses=%d", err, f.reads, parses)
	}
	f.reads, parses = 0, 0
	if _, err := s.ListAccounts(1, 10); err != nil || f.reads != 0 || parses != 0 {
		t.Fatalf("ListAccounts: err=%v reads=%d parses=%d", err, f.reads, parses)
	}
	f.reads = 0
	if _, err := s.Money(1); err != nil || f.reads != 0 {
		t.Fatalf("Money (initialized): err=%v reads=%d", err, f.reads)
	}
	f.reads, parses = 0, 0
	if id, nonce, err := s.CheckLogin("alice", "pw-alice", "1.2.3.4"); err != nil || id != 1 || nonce != "" || f.reads != 1 || parses != 1 {
		t.Fatalf("CheckLogin: id=%d nonce=%q err=%v reads=%d parses=%d", id, nonce, err, f.reads, parses)
	}
	f.reads, parses = 0, 0
	if tok, err := s.Login(Login{UserID: "alice", Password: "pw-alice", IP: "1.2.3.4"}); err != nil || tok == "" || f.reads != 1 || parses != 1 {
		t.Fatalf("Login: tok=%q err=%v reads=%d parses=%d", tok, err, f.reads, parses)
	}
	if _, err := s.Purge(1, "alice", nil); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Money(1); !errors.Is(err, store.ErrNotFound) {
		t.Fatalf("Money after purge: err=%v", err)
	}
}

func TestRequestsSweepInterval(t *testing.T) {
	var q requests
	t0 := time.Unix(1_700_000_000, 0)
	for i := 0; i < requestSweepMin+2; i++ {
		k := fmt.Sprintf("k%d", i)
		r, _ := q.begin(k, t0)
		q.end(k, r, "ok", nil, true)
	}
	// First call past TTL triggers a sweep.
	t1 := t0.Add(requestTTL + time.Second)
	for i := 0; i < requestSweepMin+2; i++ {
		q.seen[fmt.Sprintf("fresh%d", i)] = &requestReply{at: t1, done: make(chan struct{})}
	}
	q.begin("trigger", t1)
	if _, ok := q.seen["k0"]; ok {
		t.Fatal("expected expired entry k0 to be swept")
	}
	// Within requestSweepInterval, another expired entry is not swept yet.
	q.seen["stale"] = &requestReply{at: t0, done: make(chan struct{})}
	q.begin("no-sweep", t1.Add(requestSweepInterval/2))
	if _, ok := q.seen["stale"]; !ok {
		t.Fatal("swept before requestSweepInterval elapsed")
	}
	// After requestSweepInterval, it is swept.
	q.begin("sweep-again", t1.Add(requestSweepInterval))
	if _, ok := q.seen["stale"]; ok {
		t.Fatal("expected stale entry to be swept after requestSweepInterval")
	}
}

func TestStats(t *testing.T) {
	s, _, _ := newServer(t, 0)
	s.StatsLog = filepath.Join(t.TempDir(), "person.stats.jsonl")
	call := func(req string) string {
		c1, c2 := net.Pipe()
		go s.handle(c1)
		c2.Write([]byte(req))
		buf := make([]byte, 4096)
		var out []byte
		for {
			n, err := c2.Read(buf)
			out = append(out, buf[:n]...)
			if err != nil {
				break
			}
		}
		c2.Close()
		return string(out)
	}
	if got := call("PING\n"); got != "OK 0\n" {
		t.Fatalf("PING: %q", got)
	}
	if got := call("NO_SUCH_CMD\n"); got != "ERR unknown_command\n" {
		t.Fatalf("NO_SUCH_CMD: %q", got)
	}
	raw := call("STATS\n")
	_, body, ok := strings.Cut(raw, "\n")
	if !ok || !strings.HasPrefix(raw, "OK ") {
		t.Fatalf("STATS: %q", raw)
	}
	var rep svcstats.Report
	if err := json.Unmarshal([]byte(body), &rep); err != nil {
		t.Fatalf("STATS json: %v (%q)", err, body)
	}
	if rep.Commands["PING"].Count != 1 || rep.Commands["UNKNOWN"].Errors != 1 {
		t.Fatalf("unexpected stats: %+v", rep.Commands)
	}
	if _, leaked := rep.Commands["NO_SUCH_CMD"]; leaked {
		t.Fatalf("unknown command name leaked into stats map: %+v", rep.Commands)
	}
	s.writeStats()
	if b, err := os.ReadFile(s.StatsLog); err != nil || !strings.Contains(string(b), `"PING"`) {
		t.Fatalf("stats log: err=%v body=%q", err, b)
	}
}
