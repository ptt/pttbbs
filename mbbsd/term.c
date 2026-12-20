#include "bbs.h"
#include <termios.h>

#define ENABLE_MOUSE_CLICK      ESC_STR "[?1000h"
#define ENABLE_MOUSE_DRAG       ESC_STR "[?1002h"
#define ENABLE_MOUSE_MOTION     ESC_STR "[?1003h"
#define ENABLE_MOUSE_SGR        ESC_STR "[?1006h"
#define DISABLE_MOUSE_CLICK     ESC_STR "[?1000l"
#define DISABLE_MOUSE_DRAG      ESC_STR "[?1002l"
#define DISABLE_MOUSE_MOTION    ESC_STR "[?1003l"
#define DISABLE_MOUSE_SGR       ESC_STR "[?1006l"
#define ENABLE_AUTO_WRAP        ESC_STR "[?7h"
#define DISABLE_AUTO_WRAP       ESC_STR "[?7l"
#define ENABLE_DECSTBM(v)       ESC_STR "[1;" toSTR(v) "r"
#define DISABLE_DECSTBM         ESC_STR "[r"
// Home, emit an empty ST-terminated OSC 8, ask for CPR (DSR 6), then wipe
// the line in case a legacy client printed "8;;".
#define PROBE_OSC8              ESC_STR "[H" ESC_STR "]8;;" ESC_STR "\\" ESC_STR "[6n\r" ESC_STR "[K"
#define WRITEMACROSTR(v)        write(1, (v), MACROSTRLEN(v))

/* ----------------------------------------------------- */
/* basic tty control                                     */
/* ----------------------------------------------------- */
static struct termios tty_state;
static bool tty_state_saved = false;

void
init_tty(void)
{
    struct termios tty_new;

    if (tcgetattr(1, &tty_state) < 0) {
        syslog(LOG_ERR, "tcgetattr(): %m");
        return;
    }
    tty_state_saved = true;
    memcpy(&tty_new, &tty_state, sizeof(tty_new));
    tty_new.c_lflag &= ~(ICANON | ECHO | ISIG);
    /*
     * tty_new.c_cc[VTIME] = 0; tty_new.c_cc[VMIN] = 1;
     */
    cfmakeraw(&tty_new);
    tty_new.c_cflag &= ~(CSIZE|PARENB);
    tty_new.c_cflag |= CS8;
    tcsetattr(1, TCSANOW, &tty_new);
}

/* ----------------------------------------------------- */
/* init tty control code                                 */
/* ----------------------------------------------------- */

static void
sig_term_resize(int sig GCC_UNUSED)
{
    struct winsize  newsize;
    Signal(SIGWINCH, SIG_IGN);  // Prevent re-entrance

    ioctl(0, TIOCGWINSZ, &newsize);
    term_resize(newsize.ws_col, newsize.ws_row);
}

static bool decstbm_active = false;

static void
term_restore_cursor(void)
{
    int y, x;
    getyx(&y, &x);
    char buf[32];
    int len = SNPRINTF(buf, ESC_STR "[%d;%dH", y + 1, x + 1);
    write(1, buf, len);
}

int
term_set_size(int w, int h)
{
    int raw_h = h ? h : DEFAULT_TERM_ROWS;
    int raw_w = w ? w : DEFAULT_TERM_COLS;

    if (raw_h > MAX_TERM_ROWS)
    {
        if (!decstbm_active)
        {
            assert(isdigit(toSTR(MAX_TERM_ROWS)[0]));
            WRITEMACROSTR(ENABLE_DECSTBM(MAX_TERM_ROWS));
            decstbm_active = true;
            term_restore_cursor();
        }
    }
    else if (decstbm_active)
    {
        WRITEMACROSTR(DISABLE_DECSTBM);
        decstbm_active = false;
        term_restore_cursor();
    }

    /* make sure reasonable size */
    int h_crop = VALID_TERM_ROWS(raw_h);
    int w_crop = VALID_TERM_COLS(raw_w);
    int changed = (w_crop != t_columns || h_crop != t_lines);

    resizeterm(h_crop, w_crop);

    t_lines = h_crop;
    t_columns = w_crop;
    b_lines = t_lines - 1;
    p_lines = t_lines - 4;

    return changed;
}

void term_resize(int w, int h)
{
    Signal(SIGWINCH, SIG_IGN);  // Prevent re-entrance

    int changed = term_set_size(w, h);

    Signal(SIGWINCH, sig_term_resize);
    if (changed)
    {
        redrawwin();
        refresh();
    }
}

static int current_mouse_mode = MOUSE_MODE_NONE;
static bool osc8_probe_pending = false;
static bool osc8_supported = false;

bool
term_handle_cpr(int row, int col)
{
    if (!osc8_probe_pending)
        return false;
    osc8_probe_pending = false;
    osc8_supported = (row == 1 && col == 1);
    set_url_enabled(osc8_supported);
    return true;
}

bool
term_has_osc8(void)
{
    return osc8_supported;
}

void
term_enable_mouse(int mode)
{
#ifndef USE_MOUSE
    // Some terminal apps with poor parser really can't handle DEC PCS.
    return;
#endif

    const char *seq = "";
    current_mouse_mode = mode;
    if (mode == MOUSE_MODE_NONE || !HasUserFlag(UF_MOUSE)) {
        cmd_bar_set_hotspots_enabled(false);
        // Disable all mouse reporting
        seq = DISABLE_MOUSE_CLICK
              DISABLE_MOUSE_DRAG
              DISABLE_MOUSE_MOTION
              DISABLE_MOUSE_SGR;
    } else {
        cmd_bar_set_hotspots_enabled(true);
        if (mode == MOUSE_MODE_TRACK) {
            // MOUSE_MODE_TRACK (DECSET 1003 + 1006 SGR):
            // Any-event tracking (reports all hover motion, clicks, wheel)
            seq = ENABLE_MOUSE_MOTION
                  ENABLE_MOUSE_SGR;
        } else if (mode == MOUSE_MODE_DRAG) {
            // MOUSE_MODE_DRAG (DECSET 1002 + 1006 SGR):
            // Button-event tracking (reports press, drag motion, release)
            seq = DISABLE_MOUSE_MOTION
                  ENABLE_MOUSE_DRAG
                  ENABLE_MOUSE_SGR;
        } else {
            // MOUSE_MODE_CLICK (DECSET 1000 + 1006 SGR):
            // Normal tracking (reports press, release, wheel; no hover motion)
            seq = DISABLE_MOUSE_MOTION
                  ENABLE_MOUSE_CLICK
                  ENABLE_MOUSE_SGR;
        }
    }
    write(1, seq, strlen(seq));
}

void
term_disable_mouse(void)
{
    if (current_mouse_mode == MOUSE_MODE_NONE)
        return;
    term_enable_mouse(MOUSE_MODE_NONE);
}

int
term_get_mouse_mode(void)
{
    return current_mouse_mode;
}

void
term_uninit(void)
{
    term_disable_mouse();
    WRITEMACROSTR(ENABLE_AUTO_WRAP);
    if (decstbm_active) {
        WRITEMACROSTR(DISABLE_DECSTBM);
        decstbm_active = false;
    }
    if (tty_state_saved) {
        WRITEMACROSTR(ANSI_RESET "\r\n");
        tcsetattr(1, TCSANOW, &tty_state);
        tty_state_saved = false;
    }
}

int
term_init(void)
{
    Signal(SIGWINCH, sig_term_resize);
    term_enable_mouse(MOUSE_MODE_TRACK);
    WRITEMACROSTR(DISABLE_AUTO_WRAP);
    osc8_supported = false;
    osc8_probe_pending = true;
    set_url_enabled(false);
    WRITEMACROSTR(PROBE_OSC8);
    return YEA;
}

void
bell(void)
{
    refresh();
    const char c = Ctrl('G');
    write(1, &c, 1);
}

