// Copyright (c) 2026 Hung-Te Lin (piaip) <hungte@gmail.com>
// SPDX-License-Identifier: MIT

package daemon

import (
	"bufio"
	"bytes"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"bof/lib/svcmsg"
	"bof/lib/svcstats"
	"bof/lib/wire"
	"bof/service/person/client"
	"bof/service/person/store"
	"bof/siteapi"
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

func fakeAccount(rec []byte) *store.Account {
	id := rec[:16]
	if i := bytes.IndexByte(id, 0); i >= 0 {
		id = id[:i]
	}
	a := &store.Account{
		ID:        binary.LittleEndian.Uint32(rec[20:]),
		Name:      string(id),
		Published: int64(binary.LittleEndian.Uint32(rec[16:])),
		Userlevel: binary.LittleEndian.Uint32(rec[24:]),
		TwoFA:     rec[28],
		FHash:     store.Text(bytes.TrimRight(rec[29:45], "\x00")),
		Registration: store.Registration{
			Email: bytes.TrimRight(rec[68:], "\x00"),
		},
	}
	a.Counters.Money = int64(int32(binary.LittleEndian.Uint32(rec[61:])))
	a.Counters.LastHost = string(bytes.TrimRight(rec[45:61], "\x00"))
	return a
}

func fakeRecEmail(userid string, firstlogin uint32, email string) []byte {
	rec := fakeRec(userid, firstlogin)
	copy(rec[68:], email)
	return rec
}

type fakeAccounts struct {
	mu          sync.Mutex
	slots       [][]byte             // .PASSWDS of an older site: slot uid is slots[uid-1]
	noPasswds   bool                 // no .PASSWDS at all
	table       []siteapi.LegacySlot // that Import wrote
	capacity    int
	fail        bool
	totp        map[string]bool // has 2FA
	attempts    []string
	shm         map[uint32]bool
	shmSeen     map[uint32]bool
	shmReady    bool
	shmRemoved  []uint32
	shmRenamed  string
	shmCapacity int
	onFill      func()
}

func (f *fakeAccounts) CheckPassword(fhash, bhash string, pw []byte) bool {
	if bhash != "" && checkBcrypt(bhash, pw) {
		return true
	}
	return fhash != "" && string(pw) == fhash
}

func (f *fakeAccounts) ValidatePassword(fhash, bhash string) error {
	if f.fail {
		return errors.New("disk full")
	}
	return nil
}

func (f *fakeAccounts) LoadTOTP(userid string) (*store.TOTP, bool) {
	if !f.totp[userid] {
		return nil, false
	}
	return &store.TOTP{Secret: "JBSWY3DPEHPK3PXP", Backup: []store.BackupCode{{Code: "87654321"}}}, true
}

func (f *fakeAccounts) SaveTOTP(userid string, t *store.TOTP) error {
	if f.totp == nil {
		f.totp = map[string]bool{}
	}
	f.totp[userid] = t != nil
	return nil
}

func (f *fakeAccounts) Capacity() int { return f.capacity }
func (f *fakeAccounts) Count() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return len(f.shm)
}

func (f *fakeAccounts) Make(capacity int) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.shmCapacity = capacity
	if f.shm == nil {
		f.shm = map[uint32]bool{}
	}
	f.shmSeen = map[uint32]bool{}
	return nil
}

func (f *fakeAccounts) Put(e store.ShmEntry) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.shm != nil {
		f.shm[e.PersonID] = true
		if f.shmSeen != nil {
			f.shmSeen[e.PersonID] = true
		}
	}
	return nil
}

func (f *fakeAccounts) Fill(e store.ShmEntry) error {
	if f.onFill != nil {
		f.onFill()
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.shmSeen[e.PersonID] {
		return nil
	}
	if len(f.shm) >= f.shmCapacity {
		return errors.New("person SHM full")
	}
	f.shm[e.PersonID] = true
	if f.shmSeen != nil {
		f.shmSeen[e.PersonID] = true
	}
	return nil
}

func (f *fakeAccounts) Ready() {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.shmReady = true
}

func (f *fakeAccounts) Retire() {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.shm, f.shmReady = nil, false
}

func (f *fakeAccounts) Remove(id uint32) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.shmRemoved = append(f.shmRemoved, id)
	delete(f.shm, id)
	if f.shmSeen != nil {
		f.shmSeen[id] = true
	}
}

func (f *fakeAccounts) Prune() int {
	f.mu.Lock()
	defer f.mu.Unlock()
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

func (f *fakeAccounts) Rename(id uint32, to string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.shmRenamed = to
}

func (f *fakeAccounts) LogAttempt(userid string, ok bool, host string) {
	f.attempts = append(f.attempts, fmt.Sprintf("%s %v %s", userid, ok, host))
}

func newFake(n int) *fakeAccounts {
	f := &fakeAccounts{slots: make([][]byte, n), capacity: n, shm: map[uint32]bool{}}
	for i := range f.slots {
		f.slots[i] = make([]byte, fakeSize)
	}
	return f
}

func acct(rec []byte) *store.Account { return fakeAccount(rec) }

func (f *fakeAccounts) ScanDisk(fn func(int, *store.Account) error) error {
	if f.noPasswds {
		return fmt.Errorf(".PASSWDS: %w", os.ErrNotExist)
	}
	for i, r := range f.slots {
		if r[0] == 0 {
			continue
		}
		if err := fn(i+1, fakeAccount(r)); err != nil {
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
	s := NewServer(st, sess, SiteHooks{
		Shm:              f,
		CheckPassword:    f.CheckPassword,
		ValidatePassword: f.ValidatePassword,
		LoadTOTP:         f.LoadTOTP,
		SaveTOTP:         f.SaveTOTP,
		EncodeArchiveUserec: func(a *store.Account) []byte {
			return fakeRecEmail(a.Name, uint32(a.Published), string(a.Email))
		},
		LogAttempt: f.LogAttempt,
		ScanDisk:   f.ScanDisk,
	})
	s.LegacySlots = filepath.Join(dir, "legacy_slots")
	s.WriteSlots = f.writeSlots
	return s, f, st
}

func (f *fakeAccounts) writeSlots(_ string, slots []siteapi.LegacySlot, _ []siteapi.LegacySlotHolder) error {
	f.table = slots
	return nil
}

// slotPerson is who the table written has in slot, made at firstlogin.
func (f *fakeAccounts) slotPerson(slot int, firstlogin uint32) (uint32, bool) {
	if slot > len(f.table) || f.table[slot-1].PersonID == 0 || f.table[slot-1].Firstlogin != firstlogin {
		return 0, false
	}
	return f.table[slot-1].PersonID, true
}

func TestImportOnce(t *testing.T) {
	s, f, st := newServer(t, 5)
	f.slots[0] = fakeRec("young", 300)
	f.slots[2] = fakeRec("old", 100)
	f.slots[3] = fakeRec("mid", 200)
	if err := s.Import(); err != nil {
		t.Fatal(err)
	}
	if len(f.table) != 4 {
		t.Fatalf("table %v", f.table)
	}
	// Oldest first; the table tells what each slot held.
	for uid, want := range map[int]uint32{3: 1, 4: 2, 1: 3} {
		fl := uint32(fakeAccount(f.slots[uid-1]).Published)
		if id, ok := f.slotPerson(uid, fl); !ok || id != want {
			t.Errorf("slot %d: person %d, want %d", uid, id, want)
		}
		if got, err := s.Account(want); err != nil || got.ID != want {
			t.Errorf("record of #%d: %+v %v", want, got, err)
		}
	}
	if f.table[1].PersonID != 0 {
		t.Error("empty slot")
	}
	if fakeAccount(f.slots[2]).ID != 0 {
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
	p, err := st.CreateAccount("a", 1)
	if err != nil {
		t.Fatal(err)
	}
	if err := s.Import(); err != nil {
		t.Fatal(err)
	}
	if id, _ := f.slotPerson(1, 1); id != p.ID {
		t.Fatalf("a is #%d, want #%d", id, p.ID)
	}
	if id, _ := f.slotPerson(2, 2); id != p.ID+1 {
		t.Fatalf("b is #%d", id)
	}
	if _, err := s.Account(p.ID + 1); err != nil {
		t.Fatalf("b account: %v", err)
	}
}

func TestImportNewSite(t *testing.T) {
	s, f, st := newServer(t, 2)
	if err := s.Import(); err != nil {
		t.Fatal(err)
	}
	if ok, _ := st.Imported(); !ok {
		t.Fatal("not marked")
	}
	if f.table != nil {
		t.Fatalf("table of no slots %v", f.table)
	}
}

func TestImportNoPasswds(t *testing.T) {
	s, f, st := newServer(t, 2)
	f.noPasswds = true
	if _, err := st.CreateAccount("kept", 1); err != nil {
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
	if _, err := st.CreateAccount("b", 9); err != nil {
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
	if f.table != nil {
		t.Fatal("table written")
	}
	s.ImportForce = true
	if err := s.Import(); err != nil {
		t.Fatal(err)
	}
	if id, ok := f.slotPerson(1, 1); !ok || id != 2 {
		t.Fatalf("a is #%d", id)
	}
}

func TestRegisterPurgeRename(t *testing.T) {
	s, f, st := newServer(t, 2)
	if err := s.BuildShm(); err != nil {
		t.Fatal(err)
	}
	id, err := s.Register(acct(fakeRec("Neo", 500)), "")
	if err != nil || id != 1 {
		t.Fatalf("register %d %v", id, err)
	}
	if a, err := s.Account(1); err != nil || a.ID != 1 {
		t.Fatalf("account 1: %+v %v", a, err)
	}
	if _, err := s.Register(acct(fakeRec("neo", 600)), ""); !errors.Is(err, store.ErrNameTaken) {
		t.Fatalf("same name: %v", err)
	}
	if _, err := s.Register(acct(fakeRec("trin", 600)), ""); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Register(acct(fakeRec("morph", 700)), ""); !errors.Is(err, errTooManyUsers) {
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
	if a, err := s.Account(1); err != nil || a.Name != "TheOne" {
		t.Fatalf("record not renamed: %+v %v", a, err)
	}

	ar, err := s.Purge(1, "theone", nil)
	if err != nil {
		t.Fatal(err)
	}
	var a Archive
	if err := json.Unmarshal(ar, &a); err != nil || a.Person.ID != 1 || fakeAccount(a.Userec).Name != "TheOne" {
		t.Fatalf("archive %s %v", ar, err)
	}
	if id, _ := st.ByName("theone"); id != 0 {
		t.Fatal("name kept")
	}
	// Its names are never given again.
	for _, name := range []string{"neo", "TheOne"} {
		if _, err := s.Register(acct(fakeRec(name, 900)), ""); !errors.Is(err, store.ErrNameTaken) {
			t.Fatalf("name %s of a deleted account: %v", name, err)
		}
	}
	if p, _ := st.Get(1); p.Deletion != nil {
		t.Fatalf("deletion not told: %+v", p.Deletion)
	}
	// There is room again.
	if id, err := s.Register(acct(fakeRec("smith", 900)), ""); err != nil || id != 3 {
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
	if _, err := s.Register(acct(fakeRec("late", 800)), ""); err == nil {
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
	var a store.Account
	if err := c.Get(&a, "GET_ACCOUNT", client.Fields("id", 1)); err != nil || a.ID != 1 || a.Name != "Alice" ||
		a.Published != 100 || string(a.FHash) != "pw-Alice" {
		t.Fatalf("get account %+v %v", a, err)
	}
	for _, id := range []int{0, 2} {
		if _, err := c.Call("GET_ACCOUNT", client.Fields("id", id)); err != client.ErrNotFound {
			t.Fatalf("get account of none: %v", err)
		}
	}
	list := func(from, limit int) []store.Account {
		m, err := c.Call("LIST_ACCOUNTS", client.Fields("from", from, "limit", limit))
		l, err2 := wire.List[store.Account](m, "id")
		if err != nil || err2 != nil {
			t.Fatalf("list accounts %v %v", err, err2)
		}
		return l
	}
	if l := list(1, 10); len(l) != 1 || l[0].ID != 1 || l[0].Name != "Alice" {
		t.Fatalf("list accounts %+v", l)
	}
	if l := list(2, 10); len(l) != 0 {
		t.Fatalf("list accounts after %+v", l)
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
	fn := func() (svcmsg.Msg, error) {
		mu.Lock()
		runs++
		mu.Unlock()
		<-release
		return change(1, 2), nil
	}
	var wg sync.WaitGroup
	outs := make([]svcmsg.Msg, 3)
	for i := range outs {
		wg.Add(1)
		go func() {
			defer wg.Done()
			outs[i], _ = s.once("ADD_MONEY", "r1", insufficient, fn)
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
		if outs[i].Text("before") != "1" || outs[i].Text("after") != "2" {
			t.Errorf("reply %d: %q", i, outs[i])
		}
	}
	// Another command with the same request_id is another request.
	out, _ := s.once("TRANSFER", "r1", insufficient, func() (svcmsg.Msg, error) { return one("x", "y"), nil })
	if out.Text("x") != "y" {
		t.Fatalf("other command: %q", out)
	}
}

func TestBuildShmWhileChanged(t *testing.T) {
	s, f, _ := newServer(t, 5)
	for _, n := range []string{"a", "b", "c"} {
		if _, err := s.Register(acct(fakeRec(n, 100)), ""); err != nil {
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
		if _, err := s.Register(acct(fakeRec("d", 200)), ""); err != nil {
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

func TestStartShmBuildsSynchronously(t *testing.T) {
	s, f, _ := newServer(t, 2)
	if _, err := s.Register(acct(fakeRec("a", 1)), ""); err != nil {
		t.Fatal(err)
	}
	f.shm = nil
	f.shmReady = false
	s.StartShm()
	if !f.shmReady || len(f.shm) != 1 || !f.shm[1] {
		t.Fatalf("StartShm returned before SHM ready: ready=%v shm=%v", f.shmReady, f.shm)
	}
}

func TestEmailLists(t *testing.T) {
	s, _, st := newServer(t, 3)
	id, err := s.Register(acct(fakeRecEmail("neo", 10, "neo@example.com")), "")
	if err != nil {
		t.Fatal(err)
	}
	if err := st.UseEmail("neo@example.com", id); err != nil {
		t.Fatal(err)
	}
	if err := st.RecordEmailEvent(id, "neo@example.com", "unlock:sysop"); err != nil {
		t.Fatal(err)
	}
	m, err := list(st.EmailsWithTime(id))
	if err != nil {
		t.Fatal(err)
	}
	times, err := wire.List[store.EmailFirstUse](m, "email")
	if err != nil || len(times) != 1 || times[0].Email != "neo@example.com" || times[0].Time == 0 {
		t.Fatalf("times %v %v", times, err)
	}
	if m, err = list(st.EmailEvents(id)); err != nil {
		t.Fatal(err)
	}
	evs, err := wire.List[store.EmailEvent](m, "time")
	if n := len(evs); err != nil || n < 2 || evs[0].Kind != "verify" || evs[n-1].Kind != "unlock:sysop" {
		t.Fatalf("events %v %v", evs, err)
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
	if _, err := s.Register(acct(fakeRecEmail("neo", 10, "shared@example.com")), ""); !errors.Is(err, store.ErrEmailTaken) {
		t.Fatalf("taken: %v", err)
	}
	if id, _ := st.ByName("neo"); id != 0 {
		t.Fatal("refused account kept")
	}
	id, err := s.Register(acct(fakeRecEmail("neo", 10, "n.e.o+bbs@googlemail.com")), "")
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
	if _, err := s.Register(acct(fakeRecEmail("smith", 20, "new@example.com")), ""); !errors.Is(err, store.ErrEmailBlocked) {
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
		if r, _ := s.store.Registration(id); string(r.Email) != want {
			t.Fatalf("#%d email %q", id, r.Email)
		}
	}
	// From old records: never over an email, nor another's.
	if out, _ := s.RestoreEmails([]byte("3 other@x.org\n"), false); out != "restored 0 none 0 taken 0 skipped 1\n" {
		t.Fatalf("over one %q", out)
	}
	none := store.Text("")
	if _, _, err := s.ChangeRegistration(2, &store.RegistrationChange{Email: &none}, "test"); err != nil {
		t.Fatal(err)
	}
	if out, _ := s.RestoreEmails([]byte("2 o1@x.org\n"), true); out != "restored 0 none 0 taken 1 skipped 0\n" {
		t.Fatalf("over one %q", out)
	}
}

func TestAccountOpsAfterPurge(t *testing.T) {
	s, _, _ := newServer(t, 0)
	s.JWTKey = []byte("test-key")
	s.Issuer = "test"
	if _, err := s.Register(acct(fakeRec("alice", 100)), "1.2.3.4"); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Account(1); err != nil {
		t.Fatalf("Account: %v", err)
	}
	if _, err := s.ListAccounts(1, 10); err != nil {
		t.Fatalf("ListAccounts: %v", err)
	}
	if _, err := s.Money(1); err != nil {
		t.Fatalf("Money: %v", err)
	}
	if id, nonce, err := s.CheckLogin("alice", "pw-alice", "1.2.3.4"); err != nil || id != 1 || nonce != "" {
		t.Fatalf("CheckLogin: id=%d nonce=%q err=%v", id, nonce, err)
	}
	if tok, err := s.Login(Login{UserID: "alice", Password: "pw-alice", IP: "1.2.3.4"}); err != nil || tok == "" {
		t.Fatalf("Login: tok=%q err=%v", tok, err)
	}
	if _, err := s.Purge(1, "alice", nil); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Money(1); !errors.Is(err, store.ErrNotFound) {
		t.Fatalf("Money after purge: err=%v", err)
	}
}

// ask sends a request by hand, as nc -U would, and gives the reply as it is.
func ask(s *Server, req string) string {
	c1, c2 := net.Pipe()
	defer c2.Close()
	go s.rpc.ServeConn(c1)
	go io.WriteString(c2, req)
	var out bytes.Buffer
	svcmsg.Read(bufio.NewReader(io.TeeReader(c2, &out)), 1<<20)
	return out.String()
}

func TestRequests(t *testing.T) {
	s, f, _ := newServer(t, 2)
	f.slots[0] = fakeRec("Alice", 100)
	s.Import()
	bad := "ERR 21\nerror 11\nbad_request\n"
	for _, c := range [][2]string{
		{"BY_NAME 13\nname 5\nalice\n", "OK 7\nid 1\n1\n"},
		{"NAME_AVAILABLE 13\nname 5\nal1ce\n", "ERR 28\nerror 18\nbbs_name_ambiguous\n"},
		{"NAME_AVAILABLE 13\nname 5\nalice\n", "ERR 29\nerror 19\nuser_already_exists\n"},
		{"BY_NAME 0\n", bad},
		{"BY_NAME 11\nname 3\na b\n", bad},
		{"PERSON 0\n", bad},
		{"PERSON 7\nid 1\nx\n", bad},
		{"PERSON 8\nid 2\n-1\n", bad},
		{"PERSON 7\nid 9\n1\n", bad}, // longer than the message
		{"PERSON x\n", bad},
		{"PERSON 99999999999\n", bad},
		{"LIST_ACCOUNTS 0\n", bad},
		{"MONEY 7\nid 1\n1\n", "OK 10\nmoney 1\n0\n"},
		{"ADD_MONEY 33\nid 1\n1\nmoney 2\n-5\nrequest_id 1\nr\n", "ERR 32\nerror 22\nbbs_insufficient_money\n"},
		{"SET_ROLE 25\nid 1\n1\nset 10\n4294967296\n", bad},
		{"\n", bad},
	} {
		if got := ask(s, c[0]); got != c[1] {
			t.Errorf("%q: %q, want %q", c[0], got, c[1])
		}
	}
}

func TestRequestsSweepInterval(t *testing.T) {
	var q requests
	t0 := time.Unix(1_700_000_000, 0)
	for i := 0; i < requestSweepMin+2; i++ {
		k := fmt.Sprintf("k%d", i)
		r, _ := q.begin(k, t0)
		q.end(k, r, nil, nil, true)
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
	if got := ask(s, "BY_NAME 13\nname 5\nalice\n"); got != "OK 7\nid 1\n0\n" {
		t.Fatalf("BY_NAME: %q", got)
	}
	if got := ask(s, "NO_SUCH_CMD 0\n"); got != "ERR 25\nerror 15\nunknown_command\n" {
		t.Fatalf("NO_SUCH_CMD: %q", got)
	}
	raw := ask(s, "STATS 0\n")
	head, m, err := svcmsg.Read(bufio.NewReader(strings.NewReader(raw)), len(raw))
	body := m.Text("text")
	if err != nil || head != "OK" {
		t.Fatalf("STATS: %q", raw)
	}
	var rep svcstats.Report
	if err := json.Unmarshal([]byte(body), &rep); err != nil {
		t.Fatalf("STATS json: %v (%q)", err, body)
	}
	if rep.Commands["BY_NAME"].Count != 1 || rep.Commands["UNKNOWN"].Errors != 1 {
		t.Fatalf("unexpected stats: %+v", rep.Commands)
	}
	if _, leaked := rep.Commands["NO_SUCH_CMD"]; leaked {
		t.Fatalf("unknown command name leaked into stats map: %+v", rep.Commands)
	}
	s.writeStats()
	if b, err := os.ReadFile(s.StatsLog); err != nil || !strings.Contains(string(b), `"BY_NAME"`) {
		t.Fatalf("stats log: err=%v body=%q", err, b)
	}
}
