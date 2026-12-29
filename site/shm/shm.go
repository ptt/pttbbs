// Copyright (c) 2026 Hung-Te Lin (piaip) <hungte@gmail.com>
// SPDX-License-Identifier: MIT

// Package shm reads the shared memory of a running BBS without cgo: the
// board cache (SHM_t) and the persons (person_shm.h). It maps them read
// only. Where things are comes from the C headers (layout_gen.go, made by
// gen/layout.c), so a program must be built with the tree of its site, and
// Open refuses the SHM of another.
package shm

import (
	"bytes"
	"encoding/binary"
	"fmt"
	"os"
	"sync/atomic"
	"syscall"
	"unsafe"
)

var le = binary.LittleEndian

const brtReady = 0x31545242 // BRT_READY of common/bbs/cache.c

// SHM is the main SHM of the BBS.
type SHM struct{ mem []byte }

func mapFile(path string, min int) ([]byte, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	st, err := f.Stat()
	if err != nil {
		return nil, err
	}
	if st.Size() < int64(min) {
		return nil, fmt.Errorf("%s: %d bytes, want %d", path, st.Size(), min)
	}
	return syscall.Mmap(int(f.Fd()), 0, int(st.Size()), syscall.PROT_READ, syscall.MAP_SHARED)
}

// Open maps the SHM of the running BBS.
func Open() (*SHM, error) {
	mem, err := mapFile(shmPath, shmSize)
	if err != nil {
		return nil, err
	}
	s := &SHM{mem}
	if v, sz := s.load(offVersion), s.load(offSize); v != shmVersion || sz != shmSize {
		syscall.Munmap(mem)
		return nil, fmt.Errorf("%s: version %d size %d, built for %d and %d", shmPath, v, sz, shmVersion, shmSize)
	}
	if s.load(offLoaded) == 0 {
		syscall.Munmap(mem)
		return nil, fmt.Errorf("%s: not loaded yet", shmPath)
	}
	return s, nil
}

func load32(mem []byte, off int) uint32 {
	return atomic.LoadUint32((*uint32)(unsafe.Pointer(&mem[off])))
}

func (s *SHM) load(off int) uint32 { return load32(s.mem, off) }

// BoardCount is the number of places of boards in use; some may be empty.
func (s *SHM) BoardCount() int {
	return min(int(int32(s.load(offBnumber))), MaxBoard)
}

// HiddenFriendsGeneration changes with the friends of any hidden board.
func (s *SHM) HiddenFriendsGeneration() uint32 { return s.load(offHbflGeneration) }

// Board is the record of a board in the SHM itself (boardheader_t): it may
// change while read, as in C.
type Board struct {
	rec []byte
	BID int
}

// Board is the board at bid (from 1); false if there is none.
func (s *SHM) Board(bid int) (Board, bool) {
	if bid <= 0 || bid > MaxBoard {
		return Board{}, false
	}
	off := offBcache + (bid-1)*boardSize
	b := Board{s.mem[off : off+boardSize : off+boardSize], bid}
	return b, b.rec[offName] != 0
}

// cstr is the text of b up to its NUL.
func cstr(b []byte) []byte {
	if i := bytes.IndexByte(b, 0); i >= 0 {
		return b[:i]
	}
	return b
}

func (b Board) name() []byte { return cstr(b.rec[offName : offName+boardNameLen]) }

func (b Board) Name() string  { return string(b.name()) }
func (b Board) Attr() uint32  { return le.Uint32(b.rec[offAttr:]) }
func (b Board) Level() uint32 { return le.Uint32(b.rec[offLevel:]) }
func (b Board) GID() int      { return int(int32(le.Uint32(b.rec[offGid:]))) }

// Class and Title are as stored (Big5).
func (b Board) Class() []byte { return bytes.Clone(cstr(b.rec[offClass : offClass+boardClassLen])) }
func (b Board) Title() []byte { return bytes.Clone(cstr(b.rec[offDesc : offDesc+boardDescLen])) }

func (b Board) ShowsNotes() bool            { return b.rec[offBnote] != 0 }
func (b Board) Polls() int                  { return int(b.rec[offNpolls]) }
func (b Board) PetitionLimitLogins() uint8  { return b.rec[offPetitionLogins] }
func (b Board) PetitionLimitBadpost() uint8 { return b.rec[offPetitionBadpost] }
func (b Board) PostLimitLogins() uint8      { return b.rec[offPostLogins] }
func (b Board) PostLimitBadpost() uint8     { return b.rec[offPostBadpost] }
func (b Board) FastCommentPause() uint8     { return b.rec[offFastCommentPause] }

// Moderators gives the person IDs of the moderators and how many there are.
// One whose account is not known still counts, as 0.
func (b Board) Moderators() (ids [MaxBMs]uint32, n int) {
	for i := 0; i < MaxBMs; i++ {
		v := le.Uint32(b.rec[offModerators+i*userSize+offUserUnum:])
		if v == 0 {
			continue
		}
		if v&personTag != 0 {
			ids[n] = v &^ personTag
		}
		n++
	}
	return ids, n
}

// Posts is the number of posts of a board and when the last was made; 0 if
// not counted since the BBS started.
func (s *SHM) Posts(bid int) (total int, last int64) {
	if bid <= 0 || bid > MaxBoard || s.load(offBrtState) != brtReady {
		return 0, 0
	}
	rt := s.mem[offBrt+(bid-1)*brtSize:]
	return int(int32(le.Uint32(rt[offBrtTotal:]))), int64(le.Uint64(rt[offBrtLastPost:]))
}

func lower(c byte) byte {
	if 'A' <= c && c <= 'Z' {
		c += 'a' - 'A'
	}
	return c
}

// casecmp is strcasecmp of the C locale.
func casecmp[A, B ~string | ~[]byte](a A, b B) int {
	for i := 0; i < len(a) && i < len(b); i++ {
		if d := int(lower(a[i])) - int(lower(b[i])); d != 0 {
			return d
		}
	}
	return len(a) - len(b)
}

// FindBoard is the board named name, in any case.
func (s *SHM) FindBoard(name string) (Board, bool) {
	n := s.BoardCount()
	if name == "" || n <= 0 {
		return Board{}, false
	}
	// Sorted by name, unless being sorted.
	if s.load(offBbusystate) == 0 {
		for lo, hi := 0, n; lo < hi; {
			mid := (lo + hi) / 2
			b, _ := s.Board(int(int32(s.load(offBsorted+4*mid))) + 1)
			if b.rec == nil {
				break
			}
			switch c := casecmp(name, b.name()); {
			case c == 0:
				return b, true
			case c < 0:
				hi = mid
			default:
				lo = mid + 1
			}
		}
		if s.load(offBbusystate) == 0 {
			return Board{}, false
		}
	}
	for bid := 1; bid <= n; bid++ {
		if b, ok := s.Board(bid); ok && casecmp(name, b.name()) == 0 {
			return b, true
		}
	}
	return Board{}, false
}
