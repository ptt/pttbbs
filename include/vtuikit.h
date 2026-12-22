#ifndef VTUIKIT_H
#define VTUIKIT_H

#include <stdbool.h>

/*
 * vtuikit.h
 * piaip's new implementation of vtuikit
 * 
 * see vtuikit.c for license, usage, and introduction.
 */

#include "bbs.h"
#include "ansi.h"   // we need it.
#include "vtkbd.h"  // we usually use it
#include <limits.h>

/* A block_abort_signals() region, modelled as a capability for Clang's
 * thread-safety analysis: block_abort_signals() acquires abort_block,
 * restore_abort_signals() releases it, and the input entry points and the
 * usual prompts and screens on them are EXCLUDES_ABORT_BLOCK, so calling
 * one inside a region, or a path out of one that skips the restore, doesn't
 * compile. Input read through an unmarked function isn't seen; the run-time
 * check (CHECK_NOT_IN_ABORT_BLOCK) still catches it when it happens. The
 * analysis takes abort_block as a lock that can't be taken twice, so a
 * region nested in another has to be in a function of its own (which the
 * run-time depth count allows). The object exists only for the analysis;
 * nothing refers to it at run time. */
struct TSA_CAPABILITY("abort-signal block") abort_block_cap { int unused; };
extern struct abort_block_cap abort_block;
#define EXCLUDES_ABORT_BLOCK	TSA_EXCLUDES(abort_block)

// THEME DEFINITION ----------------------------------------------------
#ifndef THEME_BG
#define THEME_BG                46
#endif
#ifndef THEME_FG
#define THEME_FG                1;37
#endif
#ifndef THEME_FG2
#define THEME_FG2               1;33
#endif

// Common colors
#define VCLR_MODE               ANSI_COLOR(0;34;46)
#define VCLR_STANDOUT           ANSI_COLOR(0;30;47)
#define VCLR_MORE_STANDOUT      ANSI_COLOR(0;31;47)
#define VCLR_ALT_MODE           ANSI_COLOR(1;37;42)
#define VCLR_TITLE              ANSI_COLOR(0;THEME_FG;THEME_BG)
#define VCLR_TITLE2             ANSI_COLOR(0;THEME_FG2;THEME_BG)

// Toolkit colors
#define VCLR_HEADER             VCLR_TITLE
#define VCLR_HEADER_MID         VCLR_TITLE2
#define VCLR_HEADER_RIGHT       VCLR_HEADER

#define VCLR_HDR                VCLR_HEADER
#define VCLR_HDR2_LEFT          VCLR_HEADER
#define VCLR_HDR2_RIGHT         VCLR_STANDOUT
#define VCLR_FOOTER_CAPTION     VCLR_MODE
#define VCLR_FOOTER             VCLR_STANDOUT
#define VCLR_FOOTER_QUOTE       VCLR_MORE_STANDOUT
#define VCLR_ZA_CAPTION         VCLR_ALT_MODE
#define VCLR_MSG_FLOAT          VCLR_TITLE2
#define VCLR_MSG                ANSI_COLOR(1;36;44)
#define VCLR_PAUSE_PAD          ANSI_COLOR(1;34;44)
#define VCLR_PAUSE              ANSI_COLOR(1;37;44)
#define VCLR_QPREF_TITLE        ANSI_COLOR(0;30;47)
#define VCLR_QPREF_PROMPT       ANSI_COLOR(0)
#define VCLR_QPREF_ENTRY_KEY    ANSI_COLOR(0;1;31)
#define VCLR_QPREF_ENTRY_TEXT   ANSI_COLOR(0)
#define VCLR_QPREF_ENTRY_ACTIVE ANSI_COLOR(0;1;36)

#define VCLR_INPUT_FIELD	ANSI_COLOR(0;7)

#define VMSG_PAUSE		" 請按任意鍵繼續 "
#define VMSG_PAUSE_PAD		"▄"
#define VMSG_MSG_FLOAT		" [按任意鍵繼續]"
#define VMSG_MSG_PREFIX		" ◆ "
#define VMSG_HEADER_PREFIX	"【"
#define VMSG_HEADER_POSTFIX	"】"
#define VMSG_HDR_PREFIX		VMSG_HEADER_PREFIX
#define VMSG_HDR_POSTFIX	VMSG_HEADER_POSTFIX

#define VMSG_QPREF_TITLE        "請設定下列選項"
#define VMSG_QPREF_ENTRY        "可使用選項: "
#define VMSG_QPREF_PROMPT       "請按數字或方向鍵調整，或其它任意鍵結束"

// CONSTANT DEFINITION -------------------------------------------------
#define VCOL_MAXW		(INT16_MAX)
#define VCOL_MAXPRI		(INT16_MAX)

#define VFILL_DEFAULT		(0x00)
// #define VFILL_NO_ANSI		VFILL_DEFAULT
#define VFILL_HAS_ANSI		(0x01)
// #define VVILL_LEFT_ALIGN	VFILL_DEFAULT
#define VFILL_RIGHT_ALIGN	(0x02)
// #define VFILL_HAS_BORDER	VFILL_DEFAULT
#define VFILL_NO_BORDER		(0x08)

#define VGET_DEFAULT		(0x00)
// #define VGET_DOECHO		(VGET_DEFAULT)
#define VGET_NOECHO		(0x01)
#define VGET_LOWERCASE		(0x02)
#define VGET_DIGITS		(0x04)
#define VGET_TRANSPARENT	(0x08)
#define VGET_ASCII_ONLY		(0x10)
#define VGET_NO_NAV_EDIT	(0x40)	// disable LEFT/RIGHT/HOME/END/DEL
#define VGET_PASSWORD           (0x80)  // show only '*'
#define VGET_EV_CHATMSG         (0x100) // wake up on I_EV_CHATMSG via vkey_ex()

#define VGETSET_DUMB_TERM		(VGET_NO_NAV_EDIT)
#define VGETSET_NOECHO		        (VGET_NOECHO | VGET_ASCII_ONLY | VGETSET_DUMB_TERM)
#define VGETSET_PASSWORD		(VGET_PASSWORD | VGET_ASCII_ONLY | VGETSET_DUMB_TERM)

// DATATYPE DEFINITION -------------------------------------------------
typedef void *	VREFSCR;
typedef long	VREFCUR;

typedef short	VCOLW;
typedef short	VCOLPRI;

#define VCOL_ELLIPSIS   "…"

enum {
    VCOL_EXPAND_WEIGHTED    = 0, // distribute proportionally based on priority weight
    VCOL_EXPAND_ROUND_ROBIN = 1, // distribute 1-by-1 in round-robin fashion by priority
};

typedef struct VCOL {
    const char *label;  // column label (displayed in header)
    VCOLW minw;         // minimal width
    VCOLW maxw;         // max width
    VCOLPRI pri;        // priority (allocation order & expansion weight)

    struct {
	bool right_align: 1; // align output to right side
	bool usewhole: 1;    // draw entire column and prevent borders
    }   flags;

    char *attr;	    // default attribute
} VCOL;

#define VGETCB_NONE	(0) // do nothing
#define VGETCB_NEXT	(1) // skip to next event loop 
#define VGETCB_END	(2) // finish input
#define VGETCB_ABORT	(3) // clear buffer and finish

typedef struct {
    char    *buf;
    const int len;	// callbacks should not change this.
    int	     icurr;	// cursor position
    int	     iend;	// buffer tail (= strlen(buf))
} VGET_RUNTIME;

typedef int (*VGET_FCALLBACK)(int key, VGET_RUNTIME *prt, void *instance);
typedef struct VGET_CALLBACKS {
    VGET_FCALLBACK   peek;   // called immediately after key hit
    VGET_FCALLBACK   data;   // called before inserting character data
    VGET_FCALLBACK   change; // called after buffer changed (the key may be an editing key)
    VGET_FCALLBACK   redraw; // called before drawing input box unless VGET_NOECHO
}   VGET_CALLBACKS;

// API DEFINITION ----------------------------------------------------

// curses flavor
void prints(const char *fmt, ...) GCC_CHECK_FORMAT(1,2);
void mvprints(int y, int x, const char *fmt, ...) GCC_CHECK_FORMAT(3,4);
void mvouts(int y, int x, const char *str);

// vbuf rendering
void outs_vbuf (VBUF *v);
void outns_vbuf(VBUF *v, int n);

// input history
int  InputHistoryAdd	(const char *s);
int  InputHistoryExists	(const char *s);
void InputHistoryPrev	(char *s, int sz);
void InputHistoryNext	(char *s, int sz);

// v*: primitive rendering
void vpad   (int n, const char *pattern);	    /// pad n fields by pattern
 int vgety  (void);				    /// return cursor position (y)
 int vgetx  (void);				    /// return cursor position (x)
void vfill  (int n, int flags, const char *s);	    /// fill n-width space with s
void vbar   (const char *s);			    /// draw an expanded bar with s
void vbarlr (const char *l, const char *r);	    /// draw a left-right expanded bar with (l,r)
void vshowmsg(const char *msg);			    /// draw standard pause/message

// v*: input widgets
// int  vans(char *prompt);	// prompt at bottom and return y/n in lower case.
 int vmsg   (const char *msg) EXCLUDES_ABORT_BLOCK;				    /// draw standard pause/message and return input
 int vmsgf  (const char *fmt,...) GCC_CHECK_FORMAT(1,2) EXCLUDES_ABORT_BLOCK;    /// formatted input of vmsg
 int verror (int err, const char *msg) EXCLUDES_ABORT_BLOCK;			    /// system error message
 int vans   (const char *msg) EXCLUDES_ABORT_BLOCK;				    /// prompt and return (lowercase) single byte input

// vget: (y, x, ...)
int vgets_sz   (char *buf, size_t bufsz, int len, int flags) EXCLUDES_ABORT_BLOCK;
int vgetstr_sz (char *buf, size_t bufsz, int len, int flags, const char *str) EXCLUDES_ABORT_BLOCK;
int vgetstring_sz(char *_buf, size_t bufsz, int len, int flags, const char *defstr, const VGET_CALLBACKS *pcbs, void *instance) EXCLUDES_ABORT_BLOCK;
int vgets   (char *buf, int len, int flags) EXCLUDES_ABORT_BLOCK;		    /// input with edit box control
int vgetstr (char *buf, int len, int flags, const char *str) EXCLUDES_ABORT_BLOCK;/// input with default value
int vget    (int y, int x, const char *prompt, char *buf, int len, int mode) EXCLUDES_ABORT_BLOCK;
int vgetstring(char *_buf, int len, int flags, const char *defstr, const VGET_CALLBACKS *pcbs, void *instance) EXCLUDES_ABORT_BLOCK;
#define vgets(buf, len, flags) \
    vgets_sz((buf), __builtin_object_size((buf), 1), (len), (flags))
#define vgetstr(buf, len, flags, str) \
    vgetstr_sz((buf), __builtin_object_size((buf), 1), (len), (flags), (str))
#define vgetstring(buf, len, flags, defstr, pcbs, instance) \
    vgetstring_sz((buf), __builtin_object_size((buf), 1), (len), (flags), (defstr), (pcbs), (instance))


// vtextarea: a text area of a few rows, wrapped as typed
#define VTEXTAREA_MAX_ROWS      16
#define VTEXTAREA_BUFSZ(rows)   (SZ_COLS(STRLEN) * (rows))

typedef struct {
    const char *prompt;         // lines above the text; NULL for a default
    const char *line_prompt;    // if set, start as one line (Tab/Ctrl-I: the area)
    const char *caption;        // footer caption, e.g. " 留言 "
    const char *line_prefix;    // before the first row, e.g. "userid:"
    int max_rows;               // 0 for VTEXTAREA_MAX_ROWS
    int width;                  // columns of a row; 0 for the screen width
    int y, x;                   // top left of the prompt; y 0: from the bottom
    bool paragraphs;            // give the lines as typed, not the rows
} vtextarea_opts_t;

// Edits buf (lines split by '\n'); returns its length, 0 if given up.
int vtextarea(char *buf, size_t bufsz, const vtextarea_opts_t *opts) EXCLUDES_ABORT_BLOCK;
// The rows text takes in width columns; past VTEXTAREA_MAX_ROWS if too many.
int vtextarea_rows(const char *text, int width);

// vs_*: formatted and themed virtual screen layout
void vs_header	(const char *title,   const char *mid, const char *right,
		 void (*mid_cb)(int x_start, int x_end));	/// full header for main menu and primary lists (boards, articles, users)
void vs_draw_header(const char *title, const char *mid, const char *right,
		 void (*mid_cb)(int x_start, int x_end));	/// draw full header at top without clearing screen
void vs_hdr	(const char *title);				/// simple header for single-topic forms/dialogs (e.g., give money, mail)
void vs_hdr2	(const char *left, const char *right);		/// two-part header for category+subtitle/target/long-desc or dynamic state
void vs_draw_hdr2(const char *left, const char *right);		/// draw two-part header at top without clearing screen
// Virtual Screen Row Bitmasks
enum {
    VS_HEADER     = (1 << 0), // Row 0 (Top header)
    VS_SUB_HEADER = (1 << 1), // Row 1 (Sub header)
    VS_COL_HEADER = (1 << 2), // Row 2 (Column headers)
    VS_DATA       = (1 << 3), // Row 3 (Start of data rows)
    VS_SUB_FOOTER = (1 << 4), // Row b_lines - 1 (Sub footer)
    VS_FOOTER     = (1 << 5), // Row b_lines (Bottom footer)
};
#define VS_ROW_COUNT 6

#ifndef MAX_COL
#define MAX_COL         (t_columns - 1)
#endif
#ifndef SAFE_MAX_COL
#define SAFE_MAX_COL    (MAX_COL - 1)
#endif

int vs_row_line(int row_bit);

struct cmd_layer;
void vs_footer	(const char *caption, const char *prompt);
int  vs_footer_caption_width(const char *caption);
void vs_footer_draw_caption(const char *caption);
void nblank(int n);
void vs_cmd_bar	(int row_type, const char *prompt, const struct cmd_layer *cmd_layers);

int vs_quick_pref(int default_value, const char *title, const char *entry,
                  const char *options, const char *prompt) EXCLUDES_ABORT_BLOCK;

void vs_rectangle_simple(int l, int t, int r, int b);	// draw a single line rectangle, not filling inside interior
void vs_multi_T_table_simple(
	const char * const **t_tables,   int  n_t_tables,
	const int  *col_widths,   const int  *l_widths,
	const char *attr_caption, const char *attr_l, const char *attr_r);

// columned output
int  vs_cols_layout_ex (const VCOL* cols, VCOLW *ws, int n, int total_width, int expand_mode);
static inline int vs_cols_layout (const VCOL* cols, VCOLW *ws, int n) {
    return vs_cols_layout_ex(cols, ws, n, 0, VCOL_EXPAND_WEIGHTED);
}
void vs_cols_array  (const VCOL *cols, const VCOLW *ws, int n, const char *const *data, int num_data);
static inline void vs_cols_labels (const VCOL *cols, const VCOLW *ws, int n) {
    vs_cols_array(cols, ws, n, NULL, 0);
}
void vs_cols_v      (const VCOL *cols, const VCOLW *ws, int n, va_list ap);
void vs_cols        (const VCOL* cols, const VCOLW *ws, int n, ...);

// VREF: save and storing temporary objects (restore will also free object).
VREFSCR	vscr_save   (void);
void	vscr_restore(VREFSCR);
VREFCUR vcur_save   (void);
void	vcur_restore(VREFCUR);

void vs_locator_set(int y);
void vs_locator_clear(void);
void vs_locator_set_bounds(int top, int bottom);
int  vs_locator_handle_motion(int y, int x);
void vs_locator_on_wheel(int y, int x);
void vs_locator_reset_hover(void);
void cmd_bar_set_hotspots_enabled(bool enabled);
void cmd_bar_clear_hotspots(void);
void cmd_bar_clear_row_hotspots(int y);
bool cmd_bar_get_hotspot_rect(int y, int x, int *out_x_start, int *out_x_end);

#endif // _VTUIKIT_H
