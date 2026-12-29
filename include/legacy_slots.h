/*
 * legacy_slots.h - the frozen table of the slots of .PASSWDS.
 *
 * Copyright (c) 2026 Hung-Te Lin (piaip) <hungte@gmail.com>
 * SPDX-License-Identifier: MIT
 *
 * person.svc writes $BBSHOME/db/person.db/legacy_slots once, when it
 * imports .PASSWDS: which person each slot held then, and its firstlogin
 * (see site/service/person/legacyslots for the layout), and next to it
 * legacy_slots.history, the older holders of reused slots. Only the
 * converters of old stored values, which name an account by slot, read it.
 */

#ifndef INCLUDE_LEGACY_SLOTS_H
#define INCLUDE_LEGACY_SLOTS_H

#include <stdint.h>
#include <time.h>

#define LEGACY_SLOTS_PATH BBSHOME "/db/person.db/legacy_slots"

/* Maps the table (path NULL: LEGACY_SLOTS_PATH); the number of slots, or
 * -1 (none, or not a table). */
int      legacy_slots_open(const char *path);
void     legacy_slots_close(void);
/* The person made in slot at firstlogin (an old user_t; firstlogin 0:
 * whoever held it); 0 if not that one. */
uint32_t legacy_slot_person(int slot, uint32_t firstlogin);
/* The person in slot at time t (what keeps only the slot): the one it
 * held, if made by then; 0 if none. */
uint32_t legacy_slot_person_at(int slot, time_t t);

#endif /* INCLUDE_LEGACY_SLOTS_H */
