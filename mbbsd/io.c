#include <limits.h>
#include <sys/param.h>
#include "bbs.h"

//kcwu: 80x24 一般使用者名單 1.9k, 含 header 2.4k
// 一般文章推文頁約 2590 bytes
// 注意實際可用的空間為 N-1。
#define OBUFSIZE  3072
#define IBUFSIZE  128

// When charset encoding conversion is applied, we may need to write extra N
// bytes into buffer for one character input. Currently the number is 3 (UTF8).
# define OBUFMINSPACE (3)

// #define DBG_OUTRPT

// Synchronized output (DEC Private Mode 2026: BSU / ESU)
#define DEC2026_BSU       ESC_STR "[?2026h"
#define DEC2026_ESU       ESC_STR "[?2026l"
#define SZ_BSU            MACROSTRLEN(DEC2026_BSU)
#define SZ_ESU            MACROSTRLEN(DEC2026_ESU)
#define SYNC_FRAME_THRESHOLD (64)

enum {
    OFRAME_NONE = 0,
    OFRAME_PENDING,
    OFRAME_ACTIVE,
};

static char obuf[OBUFSIZE];
static VBUF vout, *pvout = &vout;
static int  oframe_state = OFRAME_NONE;

// we've seen such pattern - make it accessible for movie mode.
#define CLIENT_ANTI_IDLE_STR   ESC_STR "OA" ESC_STR "OB"

/* ----------------------------------------------------- */
/* debug reporting                                       */
/* ----------------------------------------------------- */
#if IS_ENABLED(CONFIG_DEBUG) || defined(DBG_OUTRPT)
// output counter
static unsigned long szTotalOutput = 0, szLastOutput = 0;
unsigned char fakeEscape = 0;

unsigned char fakeEscFilter(unsigned char c)
{
    if (!fakeEscape) return c;
    if (c == ESC_CHR) return '*';
    else if (c == '\n') return 'N';
    else if (c == '\r') return 'R';
    else if (c == '\b') return 'B';
    else if (c == '\t') return 'I';
    return c;
}

void
debug_output_buffer(void)
{
    char xbuf[STRLEN];
    SNPRINTF(xbuf, ESC_STR "[s" ESC_STR "[H" " [%lu/%lu] " ESC_STR "[u",
             szLastOutput, szTotalOutput);
    write(1, xbuf, strlen(xbuf));
    szLastOutput = 0;
}

ssize_t
debug_simple_input_buffer(unsigned char *buf GCC_UNUSED, ssize_t len)
{
    char xbuf[STRLEN];
    SNPRINTF(xbuf, ESC_STR "[s" ESC_STR "[2;1H [%ld] "
             ESC_STR "[u", len);
    write(1, xbuf, strlen(xbuf));
    return len;
}

ssize_t
debug_print_input_buffer(void *buf, ssize_t len)
{
    unsigned char *s = (unsigned char *)buf;
    int y, x, i;
    if (!s || !len)
        return len;

    getyx(&y, &x);
    move(0, 0); clrtoeol();
    prints(ANSI_RESET "Input Buffer (%d): [ ", (int)len);
    for (i = 0; i < len; i++, s++)
    {
        int c = (unsigned char)*s;
        if (!isascii(c) || !isprint(c) || c == ' ')
        {
            if (c == ESC_CHR)
                outs(ANSI_COLOR(1;36) "Esc" ANSI_RESET);
            else if (c == ' ')
                outs(ANSI_COLOR(1;36) "Sp " ANSI_RESET);
            else if (c == 0)
                prints(ANSI_COLOR(1;31) "Nul" ANSI_RESET);
            else if (c > 0 && c < ' ')
                prints(ANSI_COLOR(1;32) "^%c", c + 'A' -1);
            else
                prints(ANSI_COLOR(1;33) "[%02X]" ANSI_RESET, c);
        } else {
            outc(c);
        }
    }
    prints(" ]\n");
    move(y, x);
    return len;
}

#endif // DBG_OUTRPT

/* ----------------------------------------------------- */
/* output routines                                       */
/* ----------------------------------------------------- */

// Clears the obuf-based vbuf, to preserve the BSU in the beginning.
static void
vout_clear(VBUF *v) {
    v->head = v->tail = v->buf + SZ_BSU;
}

void
obegin_frame(void)
{
    if (oframe_state == OFRAME_NONE)
        oframe_state = OFRAME_PENDING;
}

void
oend_frame(void)
{
    if (oframe_state == OFRAME_ACTIVE) {
        vbuf_putblk(pvout, DEC2026_ESU, SZ_ESU);
    }
    oframe_state = OFRAME_NONE;
    oflush();
}

void
oflush(void)
{
    if (!vbuf_is_empty(pvout)) {
        STATINC(STAT_SYSWRITESOCKET);
        vbuf_write(pvout, 1, VBUF_RWSZ_ALL);
        vout_clear(pvout);
    }

#ifdef DBG_OUTRPT
    debug_output_buffer();
#endif

    // XXX to flush, set TCP_NODELAY instead.
    // fsync does NOT work on network sockets.
    // fsync(1);
}

inline void
output(const char *s, int len)
{
    while (len-- > 0)
        ochar(*s++);
}

int
ochar(int c)
{
#ifdef DBG_OUTRPT
    // TODO we can support converted output in future.
    c = fakeEscFilter(c);
    szTotalOutput ++;
    szLastOutput ++;
#endif // DBG_OUTRPT

    if (vbuf_space(pvout) < OBUFMINSPACE + SZ_BSU + SZ_ESU)
        oflush();

    convert_write(pvout, c);

    if (oframe_state == OFRAME_PENDING &&
        vbuf_size(pvout) >= SYNC_FRAME_THRESHOLD) {
        pvout->head = pvout->buf;
        oframe_state = OFRAME_ACTIVE;
    }

    return 0;
}

/* ----------------------------------------------------- */
/* VKey & dispatcher                                     */
/* ----------------------------------------------------- */
#define MAX_HOOKS_PER_PRIO 2

static vkey_hook_fn hook_tables[VKEY_HOOK_PRIO_MAX][MAX_HOOKS_PER_PRIO];
static int hook_counts[VKEY_HOOK_PRIO_MAX];

int
vkey_register_hook(VKeyHookPriority prio, vkey_hook_fn fn)
{
    int i;
    if (prio < 0 || prio >= VKEY_HOOK_PRIO_MAX || !fn)
        return -1;

    for (i = 0; i < hook_counts[prio]; i++) {
        if (hook_tables[prio][i] == fn)
            return 0;
    }

    assert(hook_counts[prio] < MAX_HOOKS_PER_PRIO);
    if (hook_counts[prio] >= MAX_HOOKS_PER_PRIO)
        return -1;

    hook_tables[prio][hook_counts[prio]++] = fn;
    return 0;
}

int
vkey_unregister_hook(vkey_hook_fn fn)
{
    int p, i, j;
    if (!fn) return -1;
    for (p = 0; p < VKEY_HOOK_PRIO_MAX; p++) {
        for (i = 0; i < hook_counts[p]; i++) {
            if (hook_tables[p][i] == fn) {
                for (j = i; j < hook_counts[p] - 1; j++) {
                    hook_tables[p][j] = hook_tables[p][j + 1];
                }
                hook_counts[p]--;
                return 0;
            }
        }
    }
    return -1;
}

int
vkey_dispatch_hooks(int ch)
{
    int p, i;
    for (p = 0; p < VKEY_HOOK_PRIO_MAX; p++) {
        for (i = 0; i < hook_counts[p]; i++) {
            int ret = hook_tables[p][i](ch);
            if (ret == KEY_INCOMPLETE)
                return KEY_INCOMPLETE;
            ch = ret;
        }
    }
    return ch;
}

static void GCC_UNUSED
draw_80x24() {
    int ox, oy, y, x;
    getyx(&oy, &ox);
    for (y = 0; y < 24; y++) {
        move(y, 0); prints("%d", (y + 1) % 10);
        move(y, 79); prints("%d", (y + 1) % 10);
    }
    for (int i = 0; i < 2; i++) {
        move (i * 23, 0);
        for (x = 0; x < 80; x++) {
            prints("%d", (x+1) % 10);
        }
    }
    move(oy, ox);
}

static int
system_key_hook(int ch)
{
    // BBS: utmp.svc made the utmp SHM again (a reset): sessions end.
    if (utmp_shm_retired())
        abort_bbs(0);
    if (currutmp && ch != KEY_INCOMPLETE) {
        static time4_t lastact;
        syncnow();
        /* 3 秒內超過兩 byte 才算 active, anti-antiidle.
         * 不過方向鍵等組合鍵不止 1 byte */
        if (time4_diff(now, lastact) < 3)
            currutmp->lastact = now;
        lastact = now;
    }

    switch (ch)
    {
    case Ctrl('L'):
#ifdef CTRL_L_FOR_80x24
        draw_80x24();
#endif
        redrawwin();
        refresh();
        return KEY_INCOMPLETE;

    case Ctrl('Q'):
        if (IS_ENABLED(CONFIG_DEBUG)) {
            char usage[STRLEN];
            get_memusage(sizeof(usage), usage);
            vmsg(usage);
            return KEY_INCOMPLETE;
        }
        return ch;

    case KEY_MOUSE: {
        const vtkbd_mouse_t *m = vkey_get_mouse();
        if (m && m->is_motion) {
            vs_locator_handle_motion(m->y, m->x);
            return KEY_INCOMPLETE;
        }
        return ch;
    }
    case KEY_MOUSE_RELEASE:
        return KEY_INCOMPLETE;
    }
    return ch;
}

static void
system_init_hooks(void)
{
    vkey_register_hook(VKEY_HOOK_PRIO_SYSTEM, system_key_hook);
}

const vtkbd_mouse_t *
vkey_get_mouse(void)
{
    VKEY_CTX *ctx = vkey_get_context();
    return ctx ? vtkbd_get_mouse(&ctx->vtkbd) : NULL;
}

int
vkey_get_mouse_pos(int *x, int *y)
{
    VKEY_CTX *ctx = vkey_get_context();
    if (!ctx)
        return 0;
    if (x) *x = ctx->vtkbd.mouse.x;
    if (y) *y = ctx->vtkbd.mouse.y;
    return (ctx->vtkbd.mouse.x >= 0 && ctx->vtkbd.mouse.y >= 0);
}

int
vkey_attach(int fd)
{
    VKEY_CTX *ctx = vkey_get_context();
    if (!ctx)
        return 0;
    int r = ctx->attached_fd;
    ctx->attached_fd = fd;
    return r;
}

int
vkey_detach(void)
{
    return vkey_attach(0);
}

int
vkey_attach_ipc(int fd)
{
    VKEY_CTX *ctx = vkey_get_context();
    if (!ctx)
        return 0;
    int r = ctx->ipc_fd;
    ctx->ipc_fd = fd;
    return r;
}

int
vkey_detach_ipc(void)
{
    return vkey_attach_ipc(0);
}

void
vkey_set_ipc_handler(vkey_ipc_handler_t handler)
{
    VKEY_CTX *ctx = vkey_get_context();
    if (ctx)
        ctx->ipc_handler = handler;
}

/* Re-sync the IPC fd we poll on with the IPC client library, which owns the
 * connection. Any library call (ipc_sub, ipc_chatmsg_send, a failed reconnect
 * registration...) may close the socket via ipc_disconnect(); polling the
 * stale fd number would make select() fail with EBADF (abort_bbs, kicking the
 * user) or, once the number is reused by another open(), read garbage from an
 * unrelated file. Must be called before every poll/select. */
int
vkey_sync_ipc(void)
{
    VKEY_CTX *ctx = vkey_get_context();
    if (!ctx)
        return 0;
    int fd = ipc_get_fd();
    ctx->ipc_fd = (fd > 0) ? fd : 0;
    return ctx->ipc_fd;
}

/* Max IPC packets handled per wake-up. Draining several packets at once
 * amortizes poll/refresh cost when notifications arrive in bursts. */
#define VKEY_IPC_MAX_BATCH  32

int
vkey_process_ipc(void)
{
    VKEY_CTX *ctx = vkey_get_context();
    if (!ctx)
        return 0;

    int result = 0;
    // For the handlers (e.g. the time shown with a chatmsg), once for the batch.
    syncnow();
    for (int i = 0; i < VKEY_IPC_MAX_BATCH; i++) {
        int fd = vkey_sync_ipc();
        if (fd <= 0)
            break;

        ipc_hdr_t hdr;
        char payload[1024];
        int res = ipc_read_packet(fd, &hdr, payload, sizeof(payload));
        if (res <= 0) {
            if (res < 0) {
                /* Socket error or disconnect (the library may have already
                 * closed it; don't double the reconnect backoff). */
                if (ipc_is_connected())
                    ipc_disconnect();
                vkey_sync_ipc();
            }
            break;
        }

        if (!ctx->ipc_handler)
            continue;

        /* Handlers consume and store their data themselves; to notify a
         * consumer they post a vkey event (vkey_post_event). Return value:
         * > 0 if the screen was changed and needs a refresh. */
        if (ctx->ipc_handler(&hdr, payload) > 0)
            result = 1;
    }
    return result;
}

void
vkey_post_event(int ev)
{
    VKEY_CTX *ctx = vkey_get_context();
    if (ctx)
        ctx->ev_pending |= ev;
}

int
vkey_has_event(void)
{
    VKEY_CTX *ctx = vkey_get_context();
    return ctx ? (ctx->ev_pending & ctx->ev_want) : 0;
}

int
vkey_take_event(void)
{
    VKEY_CTX *ctx = vkey_get_context();
    if (!ctx)
        return 0;
    int ev = ctx->ev_pending & ctx->ev_want;
    if (ev & VKEY_EV_PUBSUB) {
        ctx->ev_pending &= ~VKEY_EV_PUBSUB;
        return I_EV_PUBSUB;
    }
    if (ev & VKEY_EV_CHATMSG) {
        ctx->ev_pending &= ~VKEY_EV_CHATMSG;
        return I_EV_CHATMSG;
    }
    return 0;
}

int
vkey_decode(VBUF *inbuf, int raw_ch)
{
    VKEY_CTX *ctx = vkey_get_context();
    if (!ctx)
        return raw_ch;

    int ch = vtkbd_process(raw_ch, &ctx->vtkbd);
    switch (ch) {
    case KEY_INCOMPLETE:
        return KEY_INCOMPLETE;

    case KEY_ESC:
        KEY_ESC_arg = ctx->vtkbd.esc_arg;
        break;

    case KEY_CR:
        if (inbuf && vbuf_peek(inbuf) == KEY_LF)
            vbuf_pop(inbuf);
        break;

    case KEY_LF:
        return KEY_INCOMPLETE;

    case KEY_UNKNOWN:
        if (raw_ch == 'R' &&
            ctx->vtkbd.csi_prefix == 0 &&
            ctx->vtkbd.csi_inter_count == 0 &&
            ctx->vtkbd.csi_param_count == 2 &&
            term_handle_cpr(ctx->vtkbd.csi_params[0], ctx->vtkbd.csi_params[1]))
            return KEY_INCOMPLETE;
        break;
    }

    return vkey_dispatch_hooks(ch);
}

/**
 * vkey_any(): wait for a real key for "press any key" style prompts.
 * Events that are not key presses are never taken as the answer:
 * - vkey events (I_EV_*) are never requested, so never delivered here.
 * - I_OTHERDATA: the attached fd (talk/chat/chess peer) is detached while
 *   waiting, so its data stays queued in the socket for the owner of the fd
 *   to read afterwards (same as the chatmsg reply modal). Merely ignoring
 *   it would busy-loop, since the unread fd stays readable.
 */
int
vkey_any(void)
{
    int fd = vkey_detach();
    int ch;
    do {
        ch = vkey();
    } while (ch == 0 || ch == I_TIMEOUT || ch == I_OTHERDATA);
    if (fd > 0)
        vkey_attach(fd);
    return ch;
}

static int vkey_read(void);

int
vkey(void)
{
    return vkey_ex(0);
}

/* vkey_ex(events): read a key, or an I_EV_* code for a pending event in
 * `events`. The wanted set applies only to this call: anything nested in it
 * (e.g. a key hook running its own prompt via vkey()) gets its own. */
int
vkey_ex(int events)
{
    VKEY_CTX *ctx = vkey_get_context();
    if (!ctx)
        return vkey_read();
    int saved = ctx->ev_want;
    ctx->ev_want = events;
    int c = vkey_read();
    ctx->ev_want = saved;
    return c;
}

static int
vkey_read(void)
{
    int c = vk_byte();
    if (c < 0x80 || IS_SPECIAL_KEY(c) || c <= 0)
        return c;

    mb_ctx ctx;
    mb_init(&ctx);
    if (!mb_add_byte(&ctx, c)) {
        if (mb_is_error(&ctx))
            return KEY_UNKNOWN;
    }
    while (mb_pending(&ctx)) {
        int b = vk_byte();
        if (b <= 0)
            return b;
        if (!mb_is_valid_trail(b)) {
            vk_ungetc(b);
            return KEY_UNKNOWN;
        }
        if (!mb_add_byte(&ctx, b)) {
            if (mb_is_error(&ctx))
                return KEY_UNKNOWN;
        }
    }
    int ch = mb_get_char(&ctx);
    return (ch >= 0) ? ch : KEY_UNKNOWN;
}

/* ----------------------------------------------------- */
/* vbuf filter pipeline                                  */
/* ----------------------------------------------------- */

static ssize_t
dbcs_filter_process(void *buf, ssize_t len)
{
    if (!ISDBCSAWARE())
        return len;
    return vtkbd_ignore_dbcs_evil_repeats(buf, len);
}

/* tty_read
 * read from tty, abort if socket closed.
 * return: >0 = length, <=0 means read more, abort/eof is automatically processed.
 */
static ssize_t
tty_read(void *buf, ssize_t max)
{
    ssize_t l = read(0, buf, max);

    if(l == 0 || (l < 0 && !(errno == EINTR || errno == EAGAIN)))
	abort_bbs(0);

    return l;
}

ssize_t vbuf_from_tty(VBUF *v)
{
    // To prevent unnecessary vbuf copies, we will use a flat buffer and only
    // send it to a vbuf at the pipe sink.
    unsigned char buf[IBUFSIZE];
    ssize_t len = MIN(sizeof(buf), vbuf_space(v));

    static const vbuf_filter_fn tty_filters[] = {
        tty_read,
#ifdef DBG_OUTRPT
        debug_print_input_buffer,
#endif
        telnet_filter_process,
        dbcs_filter_process,
    };

    return vbuf_pipeline(
            v, buf, len, tty_filters, ARRAY_SIZE(tty_filters), convert_read);
}

/* ----------------------------------------------------- */
/* Input Output System                                   */
/* ----------------------------------------------------- */
int
init_io() {
    memcpy(obuf, DEC2026_BSU, SZ_BSU);
    vbuf_attach(pvout, obuf, OBUFSIZE);
    vout_clear(pvout);
    vkey_init();
    system_init_hooks();
    chat_init_hooks();
    angel_init_hooks();
    talk_init_hooks();
    return 0;
}

// vim:sw=4
