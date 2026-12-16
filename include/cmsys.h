#ifndef LIBBBSUTIL_H_
#define LIBBBSUTIL_H_

#include <assert.h>
#include <stdarg.h>
#include <stdint.h>
#include <stdlib.h>
#include <string.h>
#include <sys/types.h>
#include <sys/uio.h>
#include <unistd.h>
#include <stdbool.h>
#include <time.h>

#include "config.h"
#include "osdep.h"
#include "multibyte.h"

#ifdef __GNUC__
#define GCC_CHECK_FORMAT(a,b) __attribute__ ((format (printf, a, b)))
#else
#define GCC_CHECK_FORMAT(a,b)
#endif

// flags used by strip_control_sequence_ex (ECMA-48 / ANSI control sequences started by ESC)
enum STRIP_FLAG {
    STRIP_ALL = 0,
    ONLY_COLOR,	    // allow only colors (ESC [ .. m)
    NO_RELOAD	    // allow all known (color+move)
};

/* DBCS aware modes */
enum MB_STATUS {
    MB_ASCII,
    MB_LEADING,
    MB_TRAILING,
};

typedef int32_t time4_t;
typedef int64_t time8_t;

#define TIME4_INVALID ((time4_t)0)

static inline int time4_is_invalid(time4_t t) {
    return t == 0 || t == (time4_t)-1;
}

static inline int time4_is_valid(time4_t t) {
    return t != 0 && t != (time4_t)-1;
}

/* time4_t to 64-bit time_t conversion helper (Y2038 safe zero-extension) */
static inline time_t time4_to_time(time4_t t) {
    return (time_t)(uint32_t)t;
}

/* time_t to time4_t, e.g. for fileheader_t: the low 32 bits, read back as
 * unsigned by time4_to_time() (until 2106) */
static inline time4_t time_to_time4(time_t t) {
    return (time4_t)(uint32_t)t;
}

/* time4_t Y2038-safe unsigned comparison helpers */
static inline int time4_cmp(time4_t a, time4_t b) {
    uint32_t ua = (uint32_t)a, ub = (uint32_t)b;
    return (ua > ub) - (ua < ub);
}
static inline int time4_gt(time4_t a, time4_t b) { return (uint32_t)a > (uint32_t)b; }
static inline int time4_ge(time4_t a, time4_t b) { return (uint32_t)a >= (uint32_t)b; }
static inline int time4_lt(time4_t a, time4_t b) { return (uint32_t)a < (uint32_t)b; }
static inline int time4_le(time4_t a, time4_t b) { return (uint32_t)a <= (uint32_t)b; }

/* time4_t Y2038-safe unsigned arithmetic & difference helpers */
static inline int64_t time4_diff(time4_t a, time4_t b) {
    return (int64_t)(uint32_t)a - (int64_t)(uint32_t)b;
}

/* t + delta seconds (delta may be negative), wrapping around 32 bits like
 * time4_t on disk; use time4_add_sec() to catch the overflow instead. */
static inline time4_t time4_add(time4_t t, int64_t delta) {
    return (time4_t)(uint32_t)((int64_t)(uint32_t)t + delta);
}

/* A stamp later than last: last + 1 if last is not before now, else now */
static inline time4_t time4_next(time4_t last, time4_t now_time) {
    return time4_ge(last, now_time) ? time4_add(last, 1) : now_time;
}

static inline int time_days_remaining(time_t expire, time_t now_time) {
    if (expire <= now_time)
        return 0;
    return (int)((expire - now_time) / 86400 + 1);
}

// Remaining checks for ceil, usually used by checking if things expired.
static inline int time4_days_remaining(time4_t expire, time4_t now_time) {
    return time_days_remaining(time4_to_time(expire), time4_to_time(now_time));
}

/* Elapsed days calculation (floor, e.g. age, account registration days) */
static inline int time4_days_elapsed(time4_t now_time, time4_t start_time) {
    if (!time4_gt(now_time, start_time))
        return 0;
    return (int)(time4_diff(now_time, start_time) / 86400);
}

static inline int time4_add_sec(time4_t base, uint64_t seconds, time4_t *out) {
    uint64_t res = (uint64_t)(uint32_t)base + seconds;
    if (res > 0xFFFFFFFFULL)
        return -1;
    if (out)
        *out = (time4_t)(uint32_t)res;
    return 0;
}

/* Parse timestamp from fileheader filename (e.g. M.1120582370.A.1EA) */
static inline time4_t get_fhdr_stamp_ts(const char *fn) {
    if (!fn)
        return 0;
    if (fn[0] && (fn[1] == '.' || (fn[0] == '.' && fn[1] == 'd')))
        fn += 2;
    return (time4_t)strtoul(fn, NULL, 10);
}

/* Parse 12-bit AID hex suffix from fileheader filename (e.g. M.1120582370.A.1EA -> 0x1EA) */
static inline unsigned int get_fhdr_stamp_hex(const char *fn) {
    if (!fn)
        return 0;
    const char *p = strstr(fn, ".A.");
    if (!p)
        return 0;
    return (unsigned int)(strtoul(p + 3, NULL, 16) & 0xFFFU);
}

/* crypt.c */
char *fcrypt(const char *key, const char *salt);

/* daemon.c */
int daemonize(const char * pidfile, const char * logfile);
void drop_privileges(void);

/* file.c */
off_t   dashs(const char *fname);
time_t  dasht(const char *fname);
time_t  dashc(const char *fname);
/* dasht() for time4_t: fileheader_t, now and the time4 helpers */
static inline time4_t dasht4(const char *fname) {
    return time_to_time4(dasht(fname));
}
int dashl(const char *fname);
int dashf(const char *fname);
int dashd(const char *fname);
int copy_file_to_file(const char *src, const char *dst);
int copy_file_to_dir(const char *src, const char *dst);
int copy_dir_to_dir(const char *src, const char *dst);
int copy_file(const char *src, const char *dst);
int Rename(const char *src, const char *dst);
int Copy(const char *src, const char *dst);
int CopyN(const char *src, const char *dst, int n);
int AppendTail(const char *src, const char *dst, int off);
int Link(const char *src, const char *dst);
int HardLink(const char *src, const char *dst);
int Mkdir(const char *path);
int RmTree(const char *path);
int OpenCreate(const char *path, int flags);
int file_count_line(const char *file);
int file_append_len(const char *file, const char *buf, int len);
int file_append(const char *file, const char *string); // does not append "\n"
int file_appendv(const char *file, const char *fmt, va_list ap) GCC_CHECK_FORMAT(2, 0);
int file_appendf(const char *file, const char *fmt, ...) GCC_CHECK_FORMAT(2,3);
int file_append_entry(const char *file, const char *key);  // will append "\n"
int file_append_multiline(const char *file, const char *prefix, const char *string);
int file_exist_entry(const char *file, const char *key);
int file_find_entry(const char *file, const char *key);
int file_delete_entry(const char *file, const char *key, int case_sensitive);

/* lock.c */
void PttLock(int fd, int start, int size, int mode);

/* net.c */
uint32_t ipstr2int(const char *ip);
int tobind   (const char *addr);
int tobindex (const char *addr, int qlen, int (*setsock)(int), int do_listen);
int toconnect(const char *addr);
int toconnectex(const char *addr, int timeout);
int toconnect3(const char *addr, int timeout, int microseconds);
int toconnect_timed(const char *addr, int connect_timeout, int microseconds, int io_timeout);
int toread   (int fd, void *buf, int len);
int towrite  (int fd, const void *buf, int len);
int torecv   (int fd, void *buf, int len, int flag);
int tosend   (int fd, const void *buf, int len, int flag);
int send_remote_fd(int tunnel, int fd);
int recv_remote_fd(int tunnel, const char *tunnel_path);

/* sort.c */
int cmp_int(const void *a, const void *b);
int cmp_int_desc(const void * a, const void * b);
int *intbsearch(int key, const int *base0, int nmemb);
unsigned int *uintbsearch(const unsigned int key, const unsigned int *base0, const int nmemb);

/* string.h */
void str_lower(char *t, const char *s);
int str_starts_with(const char *str, const char *prefix);
int str_case_starts_with(const char *str, const char *prefix);
int str_ends_with(const char *str, const char *suffix);
int str_case_ends_with(const char *str, const char *suffix);
const char *path_basename(const char *path);
void trim(char *buf);
void chomp(char *src);
/* On-disk storage encoding (STORAGE_IS_BIG5 / STORAGE_IS_UTF8 = 0 or 1) */
#if !defined(STORAGE_IS_BIG5) && !defined(STORAGE_IS_UTF8)
#  define STORAGE_IS_BIG5 1
#  define STORAGE_IS_UTF8 0
#elif defined(STORAGE_IS_UTF8) && !defined(STORAGE_IS_BIG5)
#  define STORAGE_IS_BIG5 (!(STORAGE_IS_UTF8))
#elif defined(STORAGE_IS_BIG5) && !defined(STORAGE_IS_UTF8)
#  define STORAGE_IS_UTF8 (!(STORAGE_IS_BIG5))
#endif
#if (STORAGE_IS_BIG5 && STORAGE_IS_UTF8) || (!STORAGE_IS_BIG5 && !STORAGE_IS_UTF8)
#  error "Exactly one of STORAGE_IS_BIG5 or STORAGE_IS_UTF8 must be 1"
#endif

#define NEED_STORAGE_CONV (MB_IS_UTF8 != STORAGE_IS_UTF8)
#if MB_IS_UTF8
#  define SZ_COLS(n) ((((n) - 1) * 3 + 1) / 2 + 1)
#  define MB_CONVERT_SIZE(x) (((x) * 3 + 1) / 2 + 1)
#else
#  define SZ_COLS(n) (n)
#  define MB_CONVERT_SIZE(x) (x)
#endif
void   mbs_safe_trim(char *s);
static inline char *conv_same_storage(const char *src, char *dst, size_t sz) {
    if ((const void *)src != (const void *)dst) {
        strlcpy(dst, src, sz);
    }
    mbs_safe_trim(dst);
    return dst;
}
#if MB_IS_UTF8 && STORAGE_IS_BIG5
#  define storage_to_mb(src, dst, sz) big5_to_utf8((src), (dst), (sz))
#  define mb_to_storage(src, dst, sz) utf8_to_big5((src), (dst), (sz))
#  define storage_to_mb_n(src, slen, dst, dlen) big5_to_utf8_n((src), (slen), (dst), (dlen))
#elif MB_IS_BIG5 && STORAGE_IS_UTF8
#  define storage_to_mb(src, dst, sz) utf8_to_big5((src), (dst), (sz))
#  define mb_to_storage(src, dst, sz) big5_to_utf8((src), (dst), (sz))
#  define storage_to_mb_n(src, slen, dst, dlen) utf8_to_big5_n((src), (slen), (dst), (dlen))
#else
#  define storage_to_mb(src, dst, sz) conv_same_storage((src), (dst), (sz))
#  define mb_to_storage(src, dst, sz) conv_same_storage((src), (dst), (sz))
#  define storage_to_mb_n(src, slen, dst, dlen) conv_same_storage((src), (dst), (dlen))
#endif

/* Strings exchanged with services (nest.svc, etc) are always UTF-8. Bytes
 * that are not Big5-UAO are kept as escapes (big5_to_service_n), which the
 * services log; dual-color characters are sent as SGR 66. The UTF-8 can
 * take 4 times the bytes of the Big5. */
#if MB_IS_BIG5
#  define MB_TO_SERVICE(src, dst, sz) big5_to_service_n((src), (size_t)-1, (dst), (sz), NULL)
#  define SERVICE_TO_MB(src, dst, sz) service_to_big5_n((src), (size_t)-1, (dst), (sz))
#else
#  define MB_TO_SERVICE(src, dst, sz) conv_same_storage((src), (dst), (sz))
#  define SERVICE_TO_MB(src, dst, sz) conv_same_storage((src), (dst), (sz))
#endif
#if STORAGE_IS_BIG5
#  define STORAGE_TO_SERVICE_N(src, slen, dst, dlen) big5_to_service_n((src), (slen), (dst), (dlen), NULL)
#else
#  define STORAGE_TO_SERVICE_N(src, slen, dst, dlen) conv_same_storage((src), (dst), (dlen))
#endif
#if STORAGE_IS_BIG5
#  define SERVICE_TO_STORAGE_N(src, slen, dst, dlen) service_to_big5_n((src), (slen), (dst), (dlen))
#else
#  define SERVICE_TO_STORAGE_N(src, slen, dst, dlen) conv_same_storage((src), (dst), (dlen))
#endif

#if NEED_STORAGE_CONV
#  define TEMP_STORAGE_TO_MB_SZ(n, s) storage_to_mb((s), (char[MB_CONVERT_SIZE(n)]){0}, MB_CONVERT_SIZE(n))
#  define TEMP_MB_TO_STORAGE_SZ(n, s) mb_to_storage((s), (char[MB_CONVERT_SIZE(n)]){0}, MB_CONVERT_SIZE(n))
#else
#  define TEMP_STORAGE_TO_MB_SZ(n, s) ((char *)(s))
#  define TEMP_MB_TO_STORAGE_SZ(n, s) ((char *)(s))
#endif
#define TEMP_STORAGE_TO_MB(s) (assert(strlen(s) < ANSILINELEN), TEMP_STORAGE_TO_MB_SZ(ANSILINELEN, (s)))
#define TEMP_MB_TO_STORAGE(s) (assert(strlen(s) < ANSILINELEN), TEMP_MB_TO_STORAGE_SZ(ANSILINELEN, (s)))


#include <wchar.h>
int  mk_wcwidth(wchar_t ucs);
int  mk_wcwidth_cjk(wchar_t ucs);
int  is_cjk_ambiguous(wchar_t ucs);
int  ucs_width(int ucs);
int  mb_bytes(const char *s);
int  mb_bytes(const char *s);
int  mb_width(const char *s);
int  mb_from_vkey(int key, char *buf);
int  stream_width(const char *s);
int  stream_width_n(const char *s, int len);
int  stream_col_offset(int count, const char *s, int *real_cols);
int  strip_blank(char *cbuf, const char *buf);
int  reduce_blank(char *cbuf, const char *buf);
const char *skip_control_sequence(const char *src);
bool match_url(const char *str, int max_len, int *out_url_len);
int  match_url_continuation(const char *str, int max_len);

typedef struct {
    char url[1024];
    const char *cont_ptr;
    int cur_line_bytes_left;
    bool in_url;
    bool cont_next_line;
} url_tracker_t;

bool url_tracker_init(url_tracker_t *st, const char *p, int first_len,
                      const char *buf_end, int col);
bool url_tracker_init_from_prev_line(url_tracker_t *st, const char *curr_line,
                                     const char *buf_start, const char *buf_end);
bool url_tracker_next_line(url_tracker_t *st, const char *line_start,
                           const char *buf_end);
int  strip_control_sequence(char *buf, const char *str);
int  strip_control_sequence_ex(char *buf, const char *str, enum STRIP_FLAG flag);
void mbs_sanitize(char *str, int maxlen);
int  invalid_pname(const char *str);
int  is_number(const char *p);
char * qp_encode (char *s, size_t slen, const char *d, const char *tocode);
unsigned StringHash(const char *s);
/* DBCS utilities */
#define IS_DBCSLEAD(c)  (((unsigned char)(c)) >= 0x80)
int    mbs_remove_intr_escape(unsigned char *buf, int *len);
int    mbs_status(const char *s, int pos);
void   mbs_safe_trim(char *s);
const char *mbs_nth(const char *s, int nth);
int    mbs_wrap_row(const char *s, int len, int width);
char * mbs_strstr(const char *pool, const char *ptr);
char * mbs_strcasestr(const char *pool, const char *ptr);
int    mbs_strncasecmp(const char *s1, const char *s2, size_t len);
unsigned mbs_strcasehash(const char *s);
size_t str_iconv(
	  const char *fromcode,	/* charset of source string */
	  const char *tocode,	/* charset of destination string */
	  char *src,		/* source string */
	  size_t srclen,	/* source string length */
	  char *dst,		/* destination string */
	  size_t dstlen);
void str_decode_M3(char *str, size_t size);
void random_text_code(char *buf, size_t len);
void must_getrandom(void *buf, size_t len);

#ifndef STRLCPY
#if defined(__cplusplus)
// No good way to check array type in C++.
#define MUST_BE_ARRAY(arr)
#else
#define MUST_BE_ARRAY(arr) \
    _Static_assert(!__builtin_types_compatible_p(__typeof__(arr), __typeof__(&(arr)[0])), \
                   #arr " must be a fixed-size array, not a pointer!")
#endif
#define STRLCPY(dest, src) \
    ({ MUST_BE_ARRAY(dest); strlcpy((dest), (src), sizeof(dest)); })
#define STRLCAT(dest, src) \
    ({ MUST_BE_ARRAY(dest); strlcat((dest), (src), sizeof(dest)); })
#define SNPRINTF(dest, fmt, ...) \
    ({ MUST_BE_ARRAY(dest); snprintf((dest), sizeof(dest), (fmt), ##__VA_ARGS__); })
#endif

/* time.c */
int is_leap_year(int year);
int getHoroscope(int m, int d);
/* The ones taking a time_t are for new code; *4() for legacy time4_t fields. */
const char* Cdate4(const time4_t *clock);
const char* Cdate(time_t clock);
const char* Cdatelite4(const time4_t *clock);
const char* Cdatelite(time_t clock);
const char* CdateHM4(const time4_t *clock);
const char* CdateHM(time_t clock);
const char* Cdatedate(const time4_t * clock);
const char * Cdate_md(const time4_t * clock);
const char * Cdate_mdHM4(const time4_t * clock);
const char * Cdate_mdHM(time_t clock);
const char * Cdate_mdHMS(const time4_t * clock);

struct tm*	localtime4(const time4_t *);
struct tm*	localtime4_r(const time4_t *, struct tm *);
time4_t	time4(time4_t *);
char*	ctime4(const time4_t *);
char*	ctime4_r(const time4_t *, char *);

/* log.c */
int log_filev(const char *fn, const char *fmt, va_list ap) GCC_CHECK_FORMAT(2, 0);
int log_filef(const char *fn, const char *fmt, ...) GCC_CHECK_FORMAT(2,3);
int log_file(const char *fn, const char *msg);

/* record.c */
int get_num_records(const char *fpath, size_t size);
int get_records_keep(const char *fpath, void *rptr, size_t size, int id, size_t number, int *fd);
int get_records(const char *fpath, void *rptr, size_t size, int id, size_t number);
#define get_record(fpath, rptr, size, id) get_records(fpath, rptr, size, id, 1)
#define get_record_keep(fpath, rptr, size, id, fd) get_records_keep(fpath, rptr, size, id, 1, fd)
int apply_record(const char *fpath, int (*fptr) (void *item, void *optarg), size_t size, void *arg);
int append_record(const char *fpath, const void *record, size_t size);
int delete_records(const char *fpath, size_t size, int id, size_t num);
int substitute_record(const char *fpath, const void *rptr, size_t size, int id);
#define delete_record(fpath, size, id) delete_records(fpath, size, id, 1)
// Trims a log file to keep_ratio of max_size once it reaches max_size,
// keeping the newest whole lines (records). Returns 1 if rotated, else 0.
int rotate_text_logfile(const char *filename, off_t max_size,
                        float keep_ratio);
int rotate_bin_logfile(const char *filename, off_t record_size,
                       off_t max_size, float keep_ratio);
typedef int (*record_callback_t)(const void *ptr1, const void *ptr2);
int substitute_record2(const char *fpath,
                              const void *srcptr, const void *destptr,
                              size_t size, int id,
                              record_callback_t cb_can_substitue);
int delete_record2(const char *fpath, const void *rptr, size_t size,
                          int id, record_callback_t cb_can_substitue);
int bsearch_record(const char *fpath, const void *key,
                   int (*compar)(const void *item1, const void *item2),
                   size_t size, void *buffer);
ssize_t upper_bound_record(const char *fpath, const void *key,
			   int (*compar)(const void *item1, const void *item2),
			   size_t size, void *buffer, size_t *num);

/* vector.c */
struct Vector {
    int size;
    int length;
    int capacity;
    char *base;
    bool constant;
};

void Vector_init(struct Vector *self, const int size);
void Vector_init_const(struct Vector *self, char * base, const int length, const int size);
void Vector_delete(struct Vector *self);
void Vector_clear(struct Vector *self, const int size);
int  Vector_length(const struct Vector *self);
void Vector_resize(struct Vector *self, const int length);
void Vector_add(struct Vector *self, const char *name);
const char* Vector_get(const struct Vector *self, const int idx);
int  Vector_MaxLen(const struct Vector *list, const int offset, const int count);
int  Vector_match(const struct Vector *src, struct Vector *dst, const int key, const int pos);
void Vector_sublist(const struct Vector *src, struct Vector *dst, const char *tag);
int  Vector_remove(struct Vector *self, const char *name);
int  Vector_search(const struct Vector *self, const char *name);

/* vbuf.c */
typedef struct VBUF {
    char    *buf;
    char    *buf_end;   // (buf+capacity+1)
    char    *head;      // pointer to read  (front)
    char    *tail;      // pointer to write (end)
    size_t  capacity;
} VBUF;

// speedy inline functions
static inline size_t vbuf_size(const VBUF *v)     {
    if (v->tail >= v->head)
        return v->tail - v->head;
    else
        return v->buf_end - v->head + v->tail - v->buf;
}
static inline size_t vbuf_capacity(const VBUF *v) { return v->capacity; }
static inline size_t vbuf_space(const VBUF *v)    { return v->capacity - vbuf_size(v); }
static inline bool   vbuf_is_full(const VBUF *v)  { return !vbuf_space(v); }
static inline bool   vbuf_is_empty(const VBUF *v) { return v->head == v->tail; }

// buffer management
void vbuf_new   (VBUF *v, size_t szbuf);
void vbuf_delete(VBUF *v);
void vbuf_attach(VBUF *v, void *buf, size_t szbuf);
void vbuf_detach(VBUF *v);
void vbuf_clear (VBUF *v);

// data accessing
int  vbuf_getblk(VBUF *v, void *p, size_t sz);      // get data from vbuf, return true/false
int  vbuf_putblk(VBUF *v, const void *p, size_t sz);// put data into vbuf, return true/false
int  vbuf_peek  (const VBUF *v);		    // peek the one byte from vbuf, EOF(-1) if empty
int  vbuf_peekat(const VBUF *v, int i);		    // peek at given index, EOF(-1) if invalid index
int  vbuf_pop   (VBUF *v);			    // pop one byte from vbuf, EOF(-1) if buffer empty
int  vbuf_add   (VBUF *v, char c);		    // append one byte into vbuf, return true/false
void vbuf_popn  (VBUF *v, size_t n);		    // pop (remove) n bytes from vbuf

// search and test
int  vbuf_strchr(const VBUF *v, char c);	    // index of first location of c, otherwise EOF(-1)

// vector of C-style NULL terminated strings
char* vbuf_getstr(VBUF *v, char *s, size_t sz);	    // get a string from vbuf, return NULL if empty
int   vbuf_putstr(VBUF *v, const char *s);	    // put a string to vbuf (without NUL), return true/false
char *vbuf_cstr  (VBUF *v);			    // return flattern (unwrap) buffer and pad NUL, or NULL if empty.

#define VBUF_RWSZ_ALL (0)   // r/w until buffer full
#define VBUF_RWSZ_MIN (-1)  // r/w for minimal try (do not block for more)

// following APIs take VBUF_RWSZ_* in their sz parameter.
ssize_t vbuf_read (VBUF *v, int fd, ssize_t sz);	// read from fd to vbuf
ssize_t vbuf_write(VBUF *v, int fd, ssize_t sz);	// write from vbuf to fd
ssize_t vbuf_send (VBUF *v, int fd, ssize_t sz, int flags);
ssize_t vbuf_recv (VBUF *v, int fd, ssize_t sz, int flags);

// write from vbuf to writer (writer should return -1 for EOF/error, 0 for EAGAIN)
ssize_t vbuf_general_write(VBUF *v, ssize_t sz, void *ctx,
	ssize_t (writer)(struct iovec[2], void *ctx));
// read from reader to vbuf (reader should return -1 for EOF/error, 0 for EAGAIN)
ssize_t vbuf_general_read (VBUF *v, ssize_t sz, void *ctx,
	ssize_t (reader)(struct iovec[2], void *ctx));

// vbuf filter pipeline
typedef ssize_t (*vbuf_filter_fn)(void *buf, ssize_t len);
typedef int (*vbuf_sink_fn)(VBUF *v, const void *buf, size_t len);
ssize_t vbuf_pipeline(VBUF *v, void *buf, ssize_t len,
                      const vbuf_filter_fn *filters, int nfilters,
                      vbuf_sink_fn sink);

/* telnet.c */
struct TelnetCallback {
    void (*write_data)		(void *write_arg, int fd, const void *buf, size_t nbytes);
    void (*term_resize)		(void *resize_arg,int w, int h);
    void (*update_client_code)	(void *cc_arg,    unsigned char seq);
    void (*send_ayt)		(void *ayt_arg,   int fd);
    void (*ttype)		(void *ttype_arg, char *ttype, int ttype_len);
};

/* Some environments are now promoting complicated TERM info like
 * screen.xterm-256color */
#define TELNET_IAC_MAXLEN (32)

struct TelnetCtx {
    int fd;		// should be blocking fd
    unsigned char iac_state;
    
    unsigned char iac_quote;
    unsigned char iac_opt_req;

    unsigned char iac_buf[TELNET_IAC_MAXLEN];
    unsigned int  iac_buflen;

    const struct TelnetCallback *callback;

    // callback parameters
    void *write_arg;	// write_data
    void *resize_arg;	// term_resize
    void *cc_arg;	// update_client_code
    void *ayt_arg;	// send_ayt
    void *ttype_arg;	// term_type (ttype)
};
typedef struct TelnetCtx TelnetCtx;

TelnetCtx *telnet_create_context(void);
void       telnet_free_context  (TelnetCtx *ctx);

void telnet_ctx_init          (TelnetCtx *ctx, const struct TelnetCallback *callback, int fd);
void telnet_ctx_send_init_cmds(TelnetCtx *ctx);

void telnet_ctx_set_cc_arg    (TelnetCtx *ctx, void *arg);
void telnet_ctx_set_write_arg (TelnetCtx *ctx, void *arg);
void telnet_ctx_set_resize_arg(TelnetCtx *ctx, void *arg);
void telnet_ctx_set_ayt_arg   (TelnetCtx *ctx, void *arg);
void telnet_ctx_set_ttype_arg (TelnetCtx *ctx, void *arg);

ssize_t telnet_process        (TelnetCtx *ctx, unsigned char *buf, ssize_t size);

/* bcrypt.c */
int bcrypt_hashpass (const char *pass, const char *salt, char *hash, size_t hashlen);
int bcrypt_gensalt  (int workfactor, char *salt, size_t saltlen);
int bcrypt_checkpass(const char *pass, const char *goodhash);

/* buffer.c */
#include "buffer.h"

/* thttp.c */
#include "thttp.h"

/* 2fa.c */
/* HMAC-SHA1 (RFC 2104) of msg under key. */
void hmac_sha1(const uint8_t *key, size_t key_len,
               const uint8_t *msg, size_t msg_len, uint8_t output[20]);
/* Generate 2FA 6-digit code for a timestamp. code_out size >= 7. */
int generate_2fa(const uint8_t *secret, size_t secret_len, uint64_t timestamp, uint32_t step_seconds, char code_out[7]);
/* Generate 16-character Base32 random secret key. secret_base32 size >= 17. */
void generate_2fa_secret(char secret_base32[17]);
/* Verify 6-digit user input code against secret. Returns 1 if valid, 0 if invalid. */
int verify_2fa(const char *secret_base32, const char *user_code, int time_window);
/* Generate 8-digit random backup recovery code */
void generate_backup_code(char code_out[9]);

#endif
