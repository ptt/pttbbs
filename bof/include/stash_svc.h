/*
 * stashsvc.h - C client for stash.svc (service/stash), which stores flat
 * (root, name) -> value entries for person:<id>, community:<id>, and site.
 */
#ifndef INCLUDE_STASHSVC_H
#define INCLUDE_STASHSVC_H

#include <stddef.h>
#include <stdint.h>

void stashsvc_set_socket(const char *path);
const char *stashsvc_last_error(void);

/* Returns 0 on OK, -1 on error. */
int stashsvc_ping(void);

/* Returns 1 if found (*out_val is NUL-terminated malloc'd buffer),
 * 0 if not found, -1 on error. Caller frees *out_val. */
int stashsvc_get(const char *root, const char *name,
                 uint8_t **out_val, size_t *out_len,
                 int64_t *out_updated, int64_t *out_expires);

/* Stores raw bytes under (root, name). ttl_sec == 0 means no expiry.
 * Returns 0 on success, -1 on error. */
int stashsvc_put(const char *root, const char *name,
                 const void *val, size_t len, int64_t ttl_sec);

/* Returns 1 if deleted, 0 if absent, -1 on error. */
int stashsvc_delete(const char *root, const char *name);

/* Convenience helpers for root "person:<person_id>" (e.g. "bio", "myfav"). */
int stashsvc_get_person(uint64_t person_id, const char *name,
                        uint8_t **out_val, size_t *out_len);
int stashsvc_put_person(uint64_t person_id, const char *name,
                        const void *val, size_t len);

#endif
