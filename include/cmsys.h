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
#include "bof_charset.h"
#include "bof_util.h"

// flags used by strip_control_sequence_ex (ECMA-48 / ANSI control sequences started by ESC)
enum STRIP_FLAG {
    STRIP_ALL = 0,
    ONLY_COLOR,	    // allow only colors (ESC [ .. m)
    NO_RELOAD	    // allow all known (color+move)
};

/* crypt.c */
char *fcrypt(const char *key, const char *salt);

/* daemon.c */
int daemonize(const char * pidfile, const char * logfile);
void drop_privileges(void);

/* file.c */
time_t  dashc(const char *fname);
int dashl(const char *fname);
int copy_file_to_file(const char *src, const char *dst);
int copy_file_to_dir(const char *src, const char *dst);
int copy_dir_to_dir(const char *src, const char *dst);
int copy_file(const char *src, const char *dst);
int CopyN(const char *src, const char *dst, int n);
int AppendTail(const char *src, const char *dst, int off);
int Link(const char *src, const char *dst);
int HardLink(const char *src, const char *dst);
int file_count_line(const char *file);
int file_append_entry(const char *file, const char *key);  // will append "\n"
int file_append_multiline(const char *file, const char *prefix, const char *string);
int file_delete_entry(const char *file, const char *key, int case_sensitive);

/* lock.c */
void PttLock(int fd, int start, int size, int mode);

/* net.c */
uint32_t ipstr2int(const char *ip);
int tobind   (const char *addr);
int tobindex (const char *addr, int qlen, int (*setsock)(int), int do_listen);
int toconnect(const char *addr);
int toconnectex(const char *addr, int timeout);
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

#include <wchar.h>
int  mk_wcwidth(wchar_t ucs);
int  mk_wcwidth_cjk(wchar_t ucs);
int  is_cjk_ambiguous(wchar_t ucs);
int  ucs_width(int ucs);
int  mb_from_vkey(int key, char *buf);
int  stream_width(const char *s);
int  stream_width_n(const char *s, int len);
int  stream_col_offset(int count, const char *s, int *real_cols);
int  strip_blank(char *cbuf, const char *buf);
int  reduce_blank(char *cbuf, const char *buf);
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
int  strip_control_sequence_ex(char *buf, const char *str, enum STRIP_FLAG flag);
void mbs_sanitize(char *str, int maxlen);
int  invalid_pname(const char *str);
int  is_number(const char *p);
char * qp_encode (char *s, size_t slen, const char *d, const char *tocode);
unsigned StringHash(const char *s);
/* DBCS utilities */
int    mbs_remove_intr_escape(unsigned char *buf, int *len);
const char *mbs_nth(const char *s, int nth);
int    mbs_wrap_row(const char *s, int len, int width);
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

/* time.c */
int is_leap_year(int year);
int getHoroscope(int m, int d);
/* The ones taking a time_t are for new code; *4() for legacy time4_t fields. */
const char* Cdate4(const time4_t *clock);
const char* CdateHM4(const time4_t *clock);
const char* Cdatedate(const time4_t * clock);
const char * Cdate_md(const time4_t * clock);
const char * Cdate_mdHM4(const time4_t * clock);
const char * Cdate_mdHMS(const time4_t * clock);

struct tm*	localtime4(const time4_t *);
char*	ctime4(const time4_t *);
char*	ctime4_r(const time4_t *, char *);

/* record.c */
int get_records_keep(const char *fpath, void *rptr, size_t size, int id, size_t number, int *fd);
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
/* Verify 6-digit user input code against secret. Returns 1 if valid, 0 if invalid. */
int verify_2fa(const char *secret_base32, const char *user_code, int time_window);
#endif
