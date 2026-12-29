// Copyright (c) 2026 Hung-Te Lin (piaip) <hungte@gmail.com>
// SPDX-License-Identifier: MIT

// Package cperson calls the C client of person.svc (bof/client/person.c),
// for tests that it speaks the protocol of the daemon.
package cperson

/*
#include <stdlib.h>
#include "cmbbs.h"
#include "bof.h"
#include "person_svc.h"

// Account id, given back as it came.
static int echo_account(uint32_t id, uint32_t *made) {
    bof_bbs_account_t a;
    return person_svc_account(id, &a) < 0 ||
        person_svc_register(&a, "10.0.0.1", made) < 0 ||
        person_svc_restore(id, &a) < 0 ? -1 : 0;
}

static int list_accounts(uint32_t from, int max, int *ids, char names[][16]) {
    bof_bbs_account_t a[8];
    int n = person_svc_list_accounts(from, max > 8 ? 8 : max, a);
    for (int i = 0; i < n; i++) {
        ids[i] = a[i].id;
        strlcpy(names[i], a[i].name, sizeof(names[i]));
    }
    return n;
}

static int settings(uint32_t id) {
    person_settings_t s = {
        .set = PERSON_ST_NICKNAME | PERSON_ST_LOGINVIEW | PERSON_ST_SIGNATURE |
            PERSON_ST_COMMENT_THEME | PERSON_ST_PAGER | PERSON_ST_INVISIBLE |
            PERSON_ST_MYANGEL | PERSON_ST_TIMESETANGEL | PERSON_ST_TIMEPLAYANGEL |
            PERSON_ST_ELO | PERSON_ST_SHOW_NSFW,
        .nickname = "\xe5\xad\x97\n\"", .myangel = "", .uflag_set = 0x80000000u,
        .uflag_clear = 1, .loginview = 2, .show_nsfw = 1, .signature = 3,
        .comment_theme = 4, .pager = 0, .invisible = 1,
        .timesetangel = 0xF0000000u, .timeplayangel = 5, .chess_elo_rating = 1500,
        .exmailbox = 1, .five = {1, 0, 0}, .chc = {0, 1, -1},
    };
    return person_svc_set_settings(id, &s);
}

static int registration(uint32_t id, uint32_t *after) {
    person_registration_t r = {
        .set = PERSON_REG_EMAIL | PERSON_REG_EMAIL_VERIFIED | PERSON_REG_JUSTIFY |
            PERSON_REG_REALNAME | PERSON_REG_ADDRESS | PERSON_REG_CAREER |
            PERSON_REG_UA_VERSION,
        .email = "a@b.c", .justify = "why", .realname = "\xe5\xad\x97", .address = "",
        .career = "x", .ua_version = 7, .perm_set = 8, .perm_clear = 0x80000000u,
    };
    return person_svc_set_registration(id, &r, "reason", after);
}

static int adjust(uint32_t id, bof_bbs_counters_t *c) {
    person_adjust_t a = {
        .money = -5, .clamp = 1, .badpost = 1, .vl_count = -1, .numposts = 2,
        .numlogindays = 3,
        .set = PERSON_SET_MONEY | PERSON_SET_BADPOST | PERSON_SET_VL_COUNT |
            PERSON_SET_NUMPOSTS | PERSON_SET_NUMLOGINDAYS | PERSON_SET_TIMEVIOLATELAW |
            PERSON_SET_TIMEREMOVEBADPOST | PERSON_SET_LASTLOGIN | PERSON_SET_LASTSEEN |
            PERSON_SET_LASTHOST,
        .money_v = -9, .badpost_v = 0, .vl_count_v = 4, .numposts_v = 5,
        .numlogindays_v = 6, .timeviolatelaw = 0xF0000001u, .timeremovebadpost = 7,
        .lastlogin = 8, .lastseen = 9, .lasthost = "10.0.0.2",
    };
    return person_svc_adjust(id, &a, "reason", c);
}

static int transfer(uint32_t from, int64_t *before, int64_t *after) {
    const uint32_t to[] = {7, 8};
    return person_svc_transfer(from, 20, to, 2, 10, "reason", before, after);
}
*/
import "C"

import (
	"errors"
	"unsafe"
)

func check(r C.int) error {
	if r < 0 {
		return errors.New(C.GoString(C.person_svc_last_error()))
	}
	return nil
}

// SetSocket makes the client talk to person.svc at path.
func SetSocket(path string) { C.person_svc_set_socket(C.CString(path)) } // kept

// EchoAccount reads account id, registers and restores it; the new ID.
func EchoAccount(id uint32) (uint32, error) {
	var made C.uint32_t
	err := check(C.echo_account(C.uint32_t(id), &made))
	return uint32(made), err
}

// ListAccounts gives the IDs and names of at most 8 accounts.
func ListAccounts(from uint32, limit int) (ids []int, names []string, err error) {
	var i [8]C.int
	var s [8][16]C.char
	n := C.list_accounts(C.uint32_t(from), C.int(limit), &i[0], &s[0])
	for k := range max(int(n), 0) {
		ids, names = append(ids, int(i[k])), append(names, C.GoString(&s[k][0]))
	}
	return ids, names, check(n)
}

func Settings(id uint32) error { return check(C.settings(C.uint32_t(id))) }

func Registration(id uint32) (after uint32, err error) {
	err = check(C.registration(C.uint32_t(id), (*C.uint32_t)(unsafe.Pointer(&after))))
	return after, err
}

// Counters is what a bof_bbs_counters_t says, but the times.
type Counters struct {
	Money, Before, Posts, Days, Violated int64
	Badpost, Violations                  int
	Host                                 string
}

func Adjust(id uint32) (Counters, error) {
	var c C.bof_bbs_counters_t
	err := check(C.adjust(C.uint32_t(id), &c))
	return Counters{int64(c.money), int64(c.money_before), int64(c.numposts), int64(c.numlogindays),
		int64(c.timeviolatelaw), int(c.badpost), int(c.vl_count), C.GoString(&c.lasthost[0])}, err
}

// Transfer gives 10 to persons 7 and 8 each, from id.
func Transfer(id uint32) (before, after [3]int64, err error) {
	err = check(C.transfer(C.uint32_t(id), (*C.int64_t)(unsafe.Pointer(&before[0])),
		(*C.int64_t)(unsafe.Pointer(&after[0]))))
	return before, after, err
}

// CheckLogin gives the person, or the nonce for a 2FA code.
func CheckLogin(name, password string) (id uint32, nonce string, err error) {
	n, p := C.CString(name), C.CString(password)
	defer C.free(unsafe.Pointer(n))
	defer C.free(unsafe.Pointer(p))
	var buf [64]C.char
	r := C.person_svc_check_login(n, p, nil, (*C.uint32_t)(unsafe.Pointer(&id)), &buf[0], 64)
	return id, C.GoString(&buf[0]), check(r)
}
