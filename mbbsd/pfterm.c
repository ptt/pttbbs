//////////////////////////////////////////////////////////////////////////
// pfterm environment settings
//////////////////////////////////////////////////////////////////////////
#if defined(__linux__) && !defined(_GNU_SOURCE)
# define _GNU_SOURCE
#endif

#ifdef _PFTERM_TEST_MAIN

#define USE_PFTERM
#define FT_DBCS_NOINTRESC 1
#define DBG_TEXT_FD

#include <stdio.h>
#include <stdlib.h>
#include <string.h>
#include <ctype.h>
#include <assert.h>
#include <stdbool.h>
#include <stdint.h>
#ifndef _WIN32
# include <sys/mman.h>
#endif
static int t_lines = 24, t_columns = 80;

#else

#define HAVE_GRAYOUT
#include "bbs.h"

#ifndef FT_DBCS_NOINTRESC
# ifdef  UF_DBCS_NOINTRESC
#  define FT_DBCS_NOINTRESC (cuser.uflag & UF_DBCS_NOINTRESC)
# else
#  define FT_DBCS_NOINTRESC (0)
# endif
#endif

#ifndef FT_IS_UTF8
# define FT_IS_UTF8 (convert_mode == CONV_UTF8)
#endif

#endif

#ifndef FT_IS_UTF8
# define FT_IS_UTF8 (1)
#endif

//////////////////////////////////////////////////////////////////////////
// pfterm debug settings
//////////////////////////////////////////////////////////////////////////

// #define DBG_SHOW_DIRTY
// #define DBG_SHOW_REPRINT     // will not work if you enable SHOW_DIRTY.
// #define DBG_DISABLE_OPTMOVE
// #define DBG_DISABLE_REPRINT

//////////////////////////////////////////////////////////////////////////
// pmore style ansi
// #include "ansi.h"
//////////////////////////////////////////////////////////////////////////

#ifndef PMORE_STYLE_ANSI
#define ESC_CHR '\x1b'
#define ESC_STR "\x1b"
#define ANSI_COLOR(x) ESC_STR "[" #x "m"
#define ANSI_RESET ESC_STR "[m"
#endif // PMORE_STYLE_ANSI

#ifndef ANSI_IS_PARAM
#define ANSI_IS_PARAM(c) (c == ';' || (c >= '0' && c <= '9'))
#endif // ANSI_IS_PARAM

//////////////////////////////////////////////////////////////////////////
// grayout advanced control
// #include "grayout.h"
//////////////////////////////////////////////////////////////////////////
#ifndef GRAYOUT_DARK
#define GRAYOUT_LOCATOR (-4)
#define GRAYOUT_STANDOUT (-3)
#define GRAYOUT_LOCEND (+4)
#define GRAYOUT_COLORBOLD (-2)
#define GRAYOUT_BOLD (-1)
#define GRAYOUT_DARK (0)
#define GRAYOUT_NORM (1)
#define GRAYOUT_COLORNORM (+2)
#define GRAYOUT_STANDEND (+3)
#endif // GRAYOUT_DARK

//////////////////////////////////////////////////////////////////////////
// Typeahead
//////////////////////////////////////////////////////////////////////////
#ifndef TYPEAHEAD_NONE
#define TYPEAHEAD_NONE  (-1)
#define TYPEAHEAD_STDIN (0)
#endif // TYPEAHEAD

//////////////////////////////////////////////////////////////////////////
// pfterm: piaip's flat terminal system, a new replacement for 'screen'.
// pfterm can also be read as "Perfect Term"
//
// piaip's new implementation of terminal system (term/screen) with dirty
// map, designed and optimized for ANSI based output.
//
// "pfterm" is "piaip's flat terminal" or "perfect term", not "PTT's term"!!!
// pfterm is designed for general maple-family BBS systems, not
// specific to any branch.
//
// Author: Hung-Te Lin (piaip), Dec 2007.
//
// Copyright (c) 2007-2008 Hung-Te Lin <piaip@csie.ntu.edu.tw>
// All rights reserved.
//
// Distributed under a Non-Commercial 4clause-BSD alike license.
//
// Redistribution and use in source and binary forms, with or without
// modification, are permitted provided that the following conditions
// are met:
// 1. Redistributions of source code must retain the above copyright
//    notice, this list of conditions and the following disclaimer.
// 2. Redistributions in binary form must reproduce the above copyright
//    notice, this list of conditions and the following disclaimer in the
//    documentation and/or other materials provided with the distribution.
// 3. All advertising materials mentioning features or use of this software
//    must display appropriate acknowledgement, like:
//        This product includes software developed by Hung-Te Lin (piaip).
//    The acknowledgement can be localized with the name unchanged.
// 4. You may not exercise any of the rights granted to you above in any
//    manner that is primarily intended for or directed toward commercial
//    advantage or private monetary compensation. For avoidance of doubt,
//    using in a program providing commercial network service is also
//    prohibited.
//
// THIS SOFTWARE IS PROVIDED BY THE COPYRIGHT HOLDERS AND CONTRIBUTORS "AS
// IS" AND ANY EXPRESS OR IMPLIED WARRANTIES, INCLUDING, BUT NOT LIMITED
// TO, THE IMPLIED WARRANTIES OF MERCHANTABILITY AND FITNESS FOR A
// PARTICULAR PURPOSE ARE DISCLAIMED. IN NO EVENT SHALL THE COPYRIGHT OWNER
// OR CONTRIBUTORS BE LIABLE FOR ANY DIRECT, INDIRECT, INCIDENTAL, SPECIAL,
// EXEMPLARY, OR CONSEQUENTIAL DAMAGES (INCLUDING, BUT NOT LIMITED TO,
// PROCUREMENT OF SUBSTITUTE GOODS OR SERVICES; LOSS OF USE, DATA, OR
// PROFITS; OR BUSINESS INTERRUPTION) HOWEVER CAUSED AND ON ANY THEORY OF
// LIABILITY, WHETHER IN CONTRACT, STRICT LIABILITY, OR TORT (INCLUDING
// NEGLIGENCE OR OTHERWISE) ARISING IN ANY WAY OUT OF THE USE OF THIS
// SOFTWARE, EVEN IF ADVISED OF THE POSSIBILITY OF SUCH DAMAGE.
//
// MAJOR IMPROVEMENTS:
//  - Interpret ANSI code and maintain a virtual terminal
//  - Dual buffer for dirty map and optimized output
//
// TODO AND DONE:
//  - DBCS aware and prevent interrupting DBCS [done]
//  - optimization with relative movement [done]
//  - optimization with ENTER/clrtoeol [done]
//  - ncurses-like API [done]
//  - inansistr to output escaped string [done]
//  - handle incomplete DBCS characters [done]
//  - optimization with reprint ability [done]
//  - add auto wrap control
//
// DEPRECATED:
//  - standout() [rework getdata() and namecomplete()]
//  - talk.c (big_picture) [rework talk.c]
//
//////////////////////////////////////////////////////////////////////////
// Reference:
// http://en.wikipedia.org/wiki/ANSI_escape_code
// http://www.ecma-international.org/publications/files/ECMA-ST/Ecma-048.pdf
//////////////////////////////////////////////////////////////////////////
// The supported escapes are based on 'cons25' termcap and
// Windows 2000/XP/Vista built-in telnet.
//
// Underline is only supported by vt100 (and monochrome) so we drop it.
// Blink is supported by vt100/cons25 and we keep it.
//////////////////////////////////////////////////////////////////////////

// Experimental now
#if defined(USE_PFTERM)

//////////////////////////////////////////////////////////////////////////
// pfterm Configurations
//////////////////////////////////////////////////////////////////////////

// Prevent invalid DBCS characters
#define FTCONF_PREVENT_INVALID_DBCS

// Force to clear brefore drawing unsafe DBCS characters
#define FTCONF_CLEAR_UNSAFE_DBCS

// Some terminals use current attribute to erase background
#define FTCONF_CLEAR_SETATTR

// Some terminals (NetTerm, PacketSite) have bug in bolding attribute.
#define FTCONF_WORKAROUND_BOLD

// Use ANSI reverse video (ESC[7m) instead of swapping fg/bg colors
#undef  FTCONF_ANSI_REVERSE

// Some terminals prefer VT100 style scrolling, including Win/DOS telnet
#undef  FTCONF_USE_ANSI_SCROLL
#undef  FTCONF_USE_VT100_SCROLL

// Wrap cursor to next line when reaching end of columns
#ifndef FTCONF_AUTO_WRAP
#define FTCONF_AUTO_WRAP (0)
#endif

// Few poor terminals do not have relative move (ABCD).
#undef  FTCONF_USE_ANSI_RELMOVE

// Handling ANSI commands with 2 parameters (ex, ESC[m;nH)
// 2: Good terminals can accept any omit format (ESC[;nH)
// 1: Poor terminals (eg, Win/DOS telnet) can only omit 2nd (ESC[mH)
// 0: Very few poor terminals (eg, CrazyTerm/BBMan) cannot omit any parameters
#define FTCONF_ANSICMD2_OMIT (0)

// SGR 66 half-width / dual-color character support
// Convert SGR 66 input into latched attribute
#ifndef FTCONF_USE_DBCS_SGR66
#define FTCONF_USE_DBCS_SGR66 (1)
#endif
// Output SGR 66 when in UTF-8 mode
#ifndef FTCONF_UTF8_OUTPUT_SGR66
#define FTCONF_UTF8_OUTPUT_SGR66 (1)
#endif
// Output SGR 66 when in DBCS (Big5) mode
#ifndef FTCONF_DBCS_OUTPUT_SGR66
#define FTCONF_DBCS_OUTPUT_SGR66 (0)
#endif

//////////////////////////////////////////////////////////////////////////
// Flat Terminal Definition
//////////////////////////////////////////////////////////////////////////

#define FTSZ_MAX_COL     MAX_TERM_COLS

#define FTCHAR_ERASE     (' ')
#define FTATTR_ERASE     (0x07)
#define FTCHAR_BLANK     (' ')
#define FTATTR_DEFAULT   (FTATTR_ERASE)
#define FTCHAR_INVALID_DBCS ('?')
#define FTCHAR_TRAILING     (0xFFFF)
// #define FTATTR_TRANSPARENT (0x80)

#define FTDIRTY_CHAR    (0x01)
#define FTDIRTY_ATTR    (0x02)
#define FTDIRTY_DBCS    (0x04)
#define FTDIRTY_INVALID_DBCS (0x08)
#define FTDIRTY_RAWMOVE (0x10)
#define FTDIRTY_CLEAR_DBCS (0x20)

#define FTDBCS_SAFE     (0)     // standard DBCS
#define FTDBCS_UNSAFE   (1)     // not on all systems (better do rawmove)
#define FTDBCS_INVALID  (2)     // invalid

#define FTCMD_MAXLEN    (63)    // max escape command sequence length
#define FTATTR_MINCMD   (32)

#ifndef FTCONF_USE_ANSI_RELMOVE
# define FTMV_COST      (8)     // always ESC[m;nH will costs avg 8 bytes
#else
# define FTMV_COST      (5)     // ESC[ABCD with ESC[m;nH costs avg 4+ bytes
#endif

//////////////////////////////////////////////////////////////////////////
// Flat Terminal Data Type
//////////////////////////////////////////////////////////////////////////

typedef unsigned short ftchar;  // primitive character type (Big5 word or UCS-2)
typedef unsigned short ftattr;  // primitive attribute type
typedef uint16_t       fturl_id; // primitive URL ID type

static inline void
ftchar_fill(ftchar *p, ftchar c, size_t n)
{
    while (n-- > 0)
        *p++ = c;
}

//////////////////////////////////////////////////////////////////////////
// Flat Terminal Structure
//////////////////////////////////////////////////////////////////////////

typedef struct
{
    ftchar  *cbase[2];      // character map base per page
    ftattr  *abase[2];      // attribute map base per page
    // The current max terminal size is about 150x200 so 16 bits are enough to support
    // even one link per cell.
    fturl_id *ubase[2];     // url/meta map base per page
    uint16_t *rmap[2];      // logical row -> physical row index map
    size_t  cstride;        // character row stride (mcols + 1)
    size_t  astride;        // attribute row stride (mcols)
    size_t  ustride;        // url row stride (mcols)
    ftattr  attr;
    fturl_id url;           // active url index for outc
    ftattr  half_attr;
    int     has_half_attr;
    int     rows, cols;     // display region size
    int     y, x;
    int     sy,sx;  // stored cursor
    int     mi;     // map index, mi = current map and (1-mi) = old map
    int     dirty;
    int     scroll;

    // memory allocation
    int     mrows, mcols;
    void    *slab;
    size_t  slab_sz;

    // raw terminal status
    int     ry, rx;
    ftattr  rattr;
    fturl_id rurl;          // raw terminal current url index

    // typeahead
    char    typeahead;

    // escape command
    char    cmd[FTCMD_MAXLEN+1];
    int     szcmd;

    // OSC escape command
    char    osc_buf[ANSILINELEN];
    int     sz_osc;
    int     in_osc;
    int     osc_saw_esc;

    // Multibyte state machine
    mb_ctx  mb;
    ftattr  mb_attr;

} FlatTerm;

static FlatTerm ft;

#ifdef _WIN32
    // sorry, we support only 80x24 on Windows now.
    HANDLE hStdout;
    COORD coordBufSize = {80, 24}, coordBufCoord = {0, 0};
    SMALL_RECT winrect = {0, 0, 79, 23};
    CHAR_INFO winbuf[80*24];
#endif

//////////////////////////////////////////////////////////////////////////
// Flat Terminal Utility Macro
//////////////////////////////////////////////////////////////////////////

// ftattr (16-bit):
// low byte:  0| FG(3) | BOLD(1) | BG(3) | reserved(1) |8
// high byte: 8| LOCATOR | STANDOUT | ITALIC | UNDERLINE | BLINK | REVERSE | HIDDEN | STRIKETHROUGH |16
#define FTATTR_FGSHIFT          (0)
#define FTATTR_BGSHIFT          (4)
#define FTATTR_GETFG(x)         (((x) >> FTATTR_FGSHIFT) & 0x7)
#define FTATTR_GETBG(x)         (((x) >> FTATTR_BGSHIFT) & 0x7)
#define FTATTR_FGMASK           ((ftattr)(0x7 << FTATTR_FGSHIFT))
#define FTATTR_BGMASK           ((ftattr)(0x7 << FTATTR_BGSHIFT))
#define FTATTR_BOLD             (0x0008)

// high byte attributes (in SGR order)
// Attribute 1 was BOLD and we moved that to FG, reserving one bit
// for our special attribute 'locator'.
// Attribute 2 was DIM and not well supported by legacy terminals but now
// supported by modern terminals with 256 or full colors.
// So we want to borrow 1 and 2 for some special attributes.
#define FTATTR_LOCATOR          ((0x1 << 0) << 8)
#define FTATTR_FILL             ((0x1 << 1) << 8)
#define FTATTR_ITALIC           ((0x1 << 2) << 8)
#define FTATTR_UNDERLINE        ((0x1 << 3) << 8)
// SGR defined two blinks (fast and slow) and here we treat them the same.
#define FTATTR_BLINK            ((0x1 << 4) << 8)
#define FTATTR_REVERSE          ((0x1 << 5) << 8)
// #define FTATTR_HIDDEN        ((0x1 << 6) << 8)
// #define FTATTR_STRIKETHROUGH ((0x1 << 7) << 8)

#define FTATTR_STANDOUT         FTATTR_FILL

#define FTATTR_DEFAULT_FG       (FTATTR_GETFG(FTATTR_DEFAULT))
#define FTATTR_DEFAULT_BG       (FTATTR_GETBG(FTATTR_DEFAULT))
#define FTATTR_MAKE(f,b)        (((f)<<FTATTR_FGSHIFT)|((b)<<FTATTR_BGSHIFT))
#define FTCHAR_ISBLANK(x)       ((x) == (FTCHAR_BLANK))

static inline void
ftattr_fill(ftattr *dst, ftattr val, int count)
{
    while (count-- > 0)
        *dst++ = val;
}

static inline ftattr
fterm_resolve_attr(ftattr a)
{
    if (a & FTATTR_LOCATOR)
    {
        ftattr fg = (a & FTATTR_REVERSE) ? FTATTR_GETBG(a) : FTATTR_GETFG(a);
        if (fg == 0 || fg == 4)
            fg = 7;
        a &= ~(FTATTR_FGMASK | FTATTR_BGMASK | FTATTR_REVERSE | FTATTR_LOCATOR | FTATTR_FILL);
        a |= FTATTR_MAKE(fg, 4) | FTATTR_BOLD;
    }
    if (a & FTATTR_FILL)
    {
        a &= ~(FTATTR_FGMASK | FTATTR_BGMASK | FTATTR_REVERSE | FTATTR_FILL);
        a |= FTATTR_MAKE(0, 7);
    }
#ifndef FTCONF_ANSI_REVERSE
    if (a & FTATTR_REVERSE)
    {
        ftattr fg = FTATTR_GETFG(a);
        ftattr bg = FTATTR_GETBG(a);
        a &= ~(FTATTR_FGMASK | FTATTR_BGMASK | FTATTR_REVERSE);
        a |= FTATTR_MAKE(bg, fg);
    }
#endif
    return a;
}

static inline int
fterm_space_compatible(ftattr a, ftattr b)
{
    a = fterm_resolve_attr(a);
    b = fterm_resolve_attr(b);
    if (a == b)
        return 1;
    if ((a | b) & (FTATTR_UNDERLINE | FTATTR_REVERSE))
        return 0;
    return FTATTR_GETBG(a) == FTATTR_GETBG(b);
}

static inline ftchar *
FTCMAP(int y)
{
    return ft.cbase[ft.mi] + (size_t)ft.rmap[ft.mi][y] * ft.cstride;
}

static inline ftattr *
FTAMAP(int y)
{
    return ft.abase[ft.mi] + (size_t)ft.rmap[ft.mi][y] * ft.astride;
}

static inline fturl_id *
FTUMAP(int y)
{
    return ft.ubase[ft.mi] + (size_t)ft.rmap[ft.mi][y] * ft.ustride;
}

static inline ftchar *
FTOCMAP(int y)
{
    return ft.cbase[1 - ft.mi] + (size_t)ft.rmap[1 - ft.mi][y] * ft.cstride;
}

static inline ftattr *
FTOAMAP(int y)
{
    return ft.abase[1 - ft.mi] + (size_t)ft.rmap[1 - ft.mi][y] * ft.astride;
}

static inline fturl_id *
FTOUMAP(int y)
{
    return ft.ubase[1 - ft.mi] + (size_t)ft.rmap[1 - ft.mi][y] * ft.ustride;
}

static inline void
fturl_fill(fturl_id *dst, fturl_id val, int count)
{
    while (count-- > 0)
        *dst++ = val;
}

#define UMAP(y)    FTUMAP(y)

#define FTCROW     FTCMAP(ft.y)
#define FTAROW     FTAMAP(ft.y)
#define FTUROW     FTUMAP(ft.y)
#define FTC        (FTCROW[ft.x])
#define FTA        (FTAROW[ft.x])
#define FTU        (FTUROW[ft.x])
#define FTPC       (FTCROW+ft.x)
#define FTPA       (FTAROW+ft.x)
#define FTPU       (FTUROW+ft.x)


#define FTCHAR_ISTRAILING(x) ((unsigned int)(x) == FTCHAR_TRAILING)
#define FTDBCS_ISTAIL(x)     FTCHAR_ISTRAILING(x)

#if MB_IS_BIG5
#define FTDBCS_ISLEAD(x)      (!FTCHAR_ISTRAILING(x) && (x) >= 0x8000)
#define FTDBCS_ISSBCSPRINT(x) ((x) >= ' ' && (x) < 0x80)
#else
#define FTDBCS_ISLEAD(x)      (!FTCHAR_ISTRAILING(x) && ucs_width(x) == 2)
#define FTDBCS_ISSBCSPRINT(x) (!FTCHAR_ISTRAILING(x) && (x) >= ' ' && ucs_width(x) == 1)
#endif

#ifndef min
#define min(x,y) (((x)<(y))?(x):(y))
#endif

#ifndef max
#define max(x,y) (((x)>(y))?(x):(y))
#endif

#ifndef abs
#define abs(x) (((x)>0)?(x):-(x))
#endif

#define ranged(x,vmin,vmax) (max(min(x,vmax),vmin))


//////////////////////////////////////////////////////////////////////////
// Flat Terminal API
//////////////////////////////////////////////////////////////////////////

//// common ncurse-like library interface

// initialization
void    initscr     (void);
int     resizeterm  (int rows, int cols);
int     endwin      (void);

// attributes
ftattr  attrget     (void);
void    attrset     (ftattr attr);
void    attrsetfg   (ftattr attr);
void    attrsetbg   (ftattr attr);

// cursor
void    getyx       (int *y, int *x);
void    getmaxyx    (int *y, int *x);
void    move        (int y, int x);

// clear
void    clear       (void); // clrscr + move(0,0)
void    clrtoeol    (void); // end of line
void    clrtobot    (void);
// clear (non-ncurses)
void    clrtoln     (int ln); // clear down to ln ( excluding ln, as [y,ln) )
void    clrcurln    (void); // whole line
void    clrtobeg    (void); // begin of line
void    clrtohome   (void);
void    clrscr      (void); // clear and keep cursor untouched
void    clrregion   (int r1, int r2); // clear [r1,r2], bi-directional.

// window control
void    newwin      (int nlines, int ncols, int y, int x);

// flushing
void    refresh     (void); // optimized refresh
void    doupdate    (void); // optimized refresh, ignore input queue
void    redrawwin   (void); // invalidate whole screen
int     typeahead   (int fd);// prevent refresh if input queue is not empty

// scrolling
void    scroll      (void);     // scroll up
void    rscroll     (void);     // scroll down
void    scrl        (int rows);

// output (ncurses flavor)
void    addch       (unsigned char c);  // equivalent to outc()
void    addstr      (const char *s);    // equivalent to outs()
void    addnstr     (const char *s, int n);

// output (non-ncurses)
void    outc        (unsigned char c);
void    outs        (const char *s);
void    outns       (const char *s, int n);
void    outstr      (const char *str);  // prepare and print a complete string.
void    addstring   (const char *str);  // ncurses-like of outstr().

// readback
int     instr       (char *str);
int     innstr      (char *str, int n); // n includes \0
int     inansistr   (char *str, int n); // n includes \0

// deprecated
void    standout    (void);
void    standend    (void);

// grayout advanced control
void    grayout     (int y, int end, int level);

// hyperlink (OSC 8)
void    start_url   (const char *url);
void    end_url     (void);
const char *get_url_at(int y, int x);
void    set_url_enabled(bool enabled);

//// flat-term internal processor

int     fterm_typeahead (void);         // raw input  adapter
void    fterm_rawc      (int c);        // raw output adapter
void    fterm_rawnewline(void);         // raw output adapter
void    fterm_rawflush  (void);         // raw output adapter
void    fterm_raws      (const char *s);
void    fterm_rawurl    (fturl_id url_id);
void    fterm_rawnc     (int c, int n);
void    fterm_rawnum    (int arg);
void    fterm_rawcmd    (int arg, int defval, char c);
void    fterm_rawcmd2   (int arg1, int arg2, int defval, char c);
void    fterm_rawattr   (ftattr attr);  // optimized changing attribute
void    fterm_rawattr_half(ftattr attr); // half-width deferred changing attribute (SGR 66)
void    fterm_rawclear  (void);
void    fterm_rawclreol (void);
void    fterm_rawhome   (void);
void    fterm_rawscroll (int dy);
void    fterm_rawcursor (void);
void    fterm_rawmove   (int y, int x);
void    fterm_rawmove_opt(int y, int x);
void    fterm_rawmove_rel(int dy, int dx);
void    fterm_rawbegin  (void);
void    fterm_rawend    (void);

int     fterm_chattr    (char *s, ftattr oa, ftattr na); // size(s) > FTATTR_MINCMD
void    fterm_exec      (void);             // execute ft.cmd
void    fterm_flippage  (void);
void    fterm_dupe2bk   (void);
void    fterm_markdirty (void);             // mark as dirty
int     fterm_strdlen   (const char *s);    // length of string for display
int     fterm_prepare_str(int len);

// DBCS supporting
int     fterm_DBCS_Big5(ftchar c1, ftchar c2);

//////////////////////////////////////////////////////////////////////////
// Flat Terminal Implementation
//////////////////////////////////////////////////////////////////////////

#define fterm_markdirty() { ft.dirty = 1; }

// slab memory allocator (POSIX mmap/munmap, Windows calloc/free)
#define FTERM_PAGE_ALIGN(sz) (((sz) + 4095) & ~((size_t)4095))
#if !defined(_WIN32) && !defined(MAP_ANONYMOUS) && defined(MAP_ANON)
# define MAP_ANONYMOUS MAP_ANON
#endif

static void *
fterm_slab_alloc(size_t sz, size_t *palloc_sz)
{
#ifndef _WIN32
    size_t aligned_sz = FTERM_PAGE_ALIGN(sz);
    void *p = mmap(NULL, aligned_sz, PROT_READ | PROT_WRITE,
                   MAP_PRIVATE | MAP_ANONYMOUS, -1, 0);
    if (p == MAP_FAILED)
        return NULL;
    *palloc_sz = aligned_sz;
    return p;
#else
    void *p = calloc(1, sz);
    if (p)
        *palloc_sz = sz;
    return p;
#endif
}

static void
fterm_slab_free(void *ptr, size_t sz)
{
    if (!ptr)
        return;
#ifndef _WIN32
    munmap(ptr, sz);
#else
    (void)sz;
    free(ptr);
#endif
}

//////////////////////////////////////////////////////////////////////////
// Hyperlink (OSC 8) Support
//////////////////////////////////////////////////////////////////////////

#define MAX_URLS 64

typedef struct {
    fturl_id id;
    char *url;
} ft_url_entry;

static ft_url_entry *ft_urls;   // MAX_URLS of them, once there is a link
static fturl_id ft_next_url_id = 1;
static bool ft_url_enabled = false;

static void
fterm_url_cleanup(void)
{
    for (int i = 0; ft_urls && i < MAX_URLS; i++)
    {
        if (ft_urls[i].url)
        {
            free(ft_urls[i].url);
            ft_urls[i].url = NULL;
        }
        ft_urls[i].id = 0;
    }
    ft_next_url_id = 1;
}

static fturl_id
fterm_url_register(const char *url)
{
    if (!url || !*url)
        return 0;
    if (!ft_urls)
    {
        // Not calloc(): clang makes the only one of a fixed size static again.
        if (!(ft_urls = realloc(ft_urls, MAX_URLS * sizeof(*ft_urls))))
            return 0;
        memset(ft_urls, 0, MAX_URLS * sizeof(*ft_urls));
    }

    // Deduplication across active entries
    for (int i = 0; i < MAX_URLS; i++)
    {
        if (ft_urls[i].id != 0 && ft_urls[i].url && strcmp(ft_urls[i].url, url) == 0)
            return ft_urls[i].id;
    }

    fturl_id id = ft_next_url_id++;
    if (id == 0)
        id = ft_next_url_id++; // Avoid 0 on overflow

    int slot = (int)(id % MAX_URLS);
    if (ft_urls[slot].url)
    {
        free(ft_urls[slot].url);
        ft_urls[slot].url = NULL;
    }

    ft_urls[slot].id = id;
    ft_urls[slot].url = strdup(url);
    return id;
}

static const char *
fterm_url_get(fturl_id id)
{
    if (id == 0 || !ft_urls)
        return NULL;
    int slot = (int)(id % MAX_URLS);
    if (ft_urls[slot].id == id)
        return ft_urls[slot].url;
    return NULL;
}

// URLs are written raw to the client inside OSC 8 (see fterm_rawurl), so
// only printable ASCII (0x20-0x7E) is allowed. ESC, BEL and other C0
// controls, DEL and 8-bit (C1) bytes could terminate the OSC early and
// inject arbitrary escape sequences into the client terminal.
//
// Only http:// and https:// targets are allowed, matching the auto-linker
// policy in match_url(). Content authors control OSC 8 link targets, so
// without this a link could use javascript:, file:, data: or a custom
// protocol-handler scheme, or point somewhere other than its visible text.
static int
fterm_url_is_safe(const char *url)
{
    if (strncasecmp(url, "http://", 7) != 0 &&
        strncasecmp(url, "https://", 8) != 0)
        return 0;

    for (const unsigned char *p = (const unsigned char *)url; *p; p++)
    {
        if (*p < 0x20 || *p > 0x7E)
            return 0;
    }
    return 1;
}

void
start_url(const char *url)
{
    if (!url || !*url || !fterm_url_is_safe(url))
    {
        end_url();
        return;
    }
    ft.url = fterm_url_register(url);
}

void
end_url(void)
{
    ft.url = 0;
}

const char *
get_url_at(int y, int x)
{
    if (y < 0 || y >= ft.rows || x < 0 || x >= ft.cols)
        return NULL;
    return fterm_url_get(FTUMAP(y)[x]);
}

void
set_url_enabled(bool enabled)
{
    ft_url_enabled = enabled;
}

void
fterm_rawurl(fturl_id url_id)
{
    if (!ft_url_enabled)
        url_id = 0;
    if (ft.rurl == url_id)
        return;

    const char *url = fterm_url_get(url_id);
    if (url && *url && fterm_url_is_safe(url))
    {
        fterm_raws(ESC_STR "]8;;");
        fterm_raws(url);
        fterm_raws(ESC_STR "\\");
        ft.rurl = url_id;
    }
    else
    {
        if (ft.rurl != 0)
        {
            fterm_raws(ESC_STR "]8;;" ESC_STR "\\");
            ft.rurl = 0;
        }
    }
}

static void __attribute__((unused))
fterm_exec_osc(const char *buf)
{
    // Format: 8;<params>;<url>
    if (buf[0] == '8' && buf[1] == ';')
    {
        const char *p = strchr(buf + 2, ';');
        if (p)
        {
            const char *url = p + 1;
            if (*url)
                start_url(url);
            else
                end_url();
        }
    }
}

// initialization

void
initscr(void)
{
#ifdef _WIN32
    hStdout = GetStdHandle(STD_OUTPUT_HANDLE);
    SetConsoleScreenBufferSize(hStdout, coordBufSize);
    SetConsoleCursorPosition(hStdout, coordBufCoord);
#endif

    fterm_url_cleanup();
    memset(&ft, 0, sizeof(ft));
    ft.attr = ft.rattr = FTATTR_DEFAULT;
    ft.url = ft.rurl = 0;
    resizeterm(t_lines, t_columns);

    // clear both pages
    ft.mi = 0; clrscr();
    ft.mi = 1; clrscr();
    ft.mi = 0;

    // typeahead
    ft.typeahead = 1;

    fterm_rawclear();
    move(0, 0);
}

int
endwin(void)
{
    // fterm_rawclear();
    fterm_rawurl(0);
    fterm_url_cleanup();
    fterm_slab_free(ft.slab, ft.slab_sz);
    memset(&ft, 0, sizeof(ft));
    return 0;
}

int
resizeterm(int rows, int cols)
{
    int dirty = 0, mi = 0, i = 0;

    // adjust memory only for increasing buffer
    if (rows > ft.mrows || cols > ft.mcols)
    {
        int new_mrows = max(ft.mrows, rows);
        int new_mcols = max(ft.mcols, cols);
        size_t cstride = (size_t)(new_mcols + 1);
        size_t astride = (size_t)new_mcols;
        size_t ustride = (size_t)new_mcols;
        size_t aplane_cells = (size_t)new_mrows * astride;
        size_t aplane_bytes = aplane_cells * sizeof(ftattr);
        size_t cplane_bytes = (size_t)new_mrows * cstride * sizeof(ftchar);
        size_t rmap_bytes = 2 * (size_t)new_mrows * sizeof(uint16_t);
        size_t uplane_cells = (size_t)new_mrows * ustride;
        size_t uplane_bytes = uplane_cells * sizeof(fturl_id);
        size_t req_sz = 2 * aplane_bytes + 2 * uplane_bytes + rmap_bytes + 2 * cplane_bytes;

        size_t new_slab_sz = 0;
        void *new_slab = fterm_slab_alloc(req_sz, &new_slab_sz);
        assert(new_slab != NULL);

        // Layout order: amap planes (align 2) -> umap planes (align 2) -> rmap[0..1] (align 2) -> cmap planes (align 1)
        char *p = (char *)new_slab;
        ftattr *new_abase[2];
        fturl_id *new_ubase[2];
        uint16_t *new_rmap[2];
        ftchar *new_cbase[2];

        for (mi = 0; mi < 2; mi++)
        {
            new_abase[mi] = (ftattr *)p; p += aplane_bytes;
            ftattr_fill(new_abase[mi], FTATTR_ERASE, aplane_cells);
        }

        for (mi = 0; mi < 2; mi++)
        {
            new_ubase[mi] = (fturl_id *)p; p += uplane_bytes;
            memset(new_ubase[mi], 0, uplane_bytes);
        }

        for (mi = 0; mi < 2; mi++)
        {
            new_rmap[mi] = (uint16_t *)p; p += new_mrows * sizeof(uint16_t);
            for (i = 0; i < new_mrows; i++)
                new_rmap[mi][i] = (uint16_t)i;
        }

        for (mi = 0; mi < 2; mi++)
        {
            new_cbase[mi] = (ftchar *)p; p += cplane_bytes;
            ftchar_fill(new_cbase[mi], FTCHAR_ERASE, (size_t)new_mrows * cstride);
            for (i = 0; i < new_mrows; i++)
                new_cbase[mi][i * cstride + new_mcols] = 0;
        }

        if (ft.slab)
        {
            for (mi = 0; mi < 2; mi++)
            {
                for (i = 0; i < ft.mrows; i++)
                {
                    size_t old_row = (size_t)ft.rmap[mi][i];
                    memcpy(new_cbase[mi] + i * cstride, ft.cbase[mi] + old_row * ft.cstride, (size_t)ft.mcols * sizeof(ftchar));
                    memcpy(new_abase[mi] + i * astride, ft.abase[mi] + old_row * ft.astride, (size_t)ft.mcols * sizeof(ftattr));
                    memcpy(new_ubase[mi] + i * ustride, ft.ubase[mi] + old_row * ft.ustride, (size_t)ft.mcols * sizeof(fturl_id));
                }
            }
            fterm_slab_free(ft.slab, ft.slab_sz);
        }

        ft.cbase[0] = new_cbase[0];
        ft.cbase[1] = new_cbase[1];
        ft.abase[0] = new_abase[0];
        ft.abase[1] = new_abase[1];
        ft.ubase[0] = new_ubase[0];
        ft.ubase[1] = new_ubase[1];
        ft.rmap[0] = new_rmap[0];
        ft.rmap[1] = new_rmap[1];
        ft.cstride = cstride;
        ft.astride = astride;
        ft.ustride = ustride;
        ft.slab = new_slab;
        ft.slab_sz = new_slab_sz;
        ft.mrows = new_mrows;
        ft.mcols = new_mcols;
        dirty = 1;
    }

    // clear new exposed buffer after resized
    // because we will redawwin(), so need to change front buffer only.
    for (i = ft.rows; i < rows; i++)
    {
        ftchar_fill(FTCMAP(i), FTCHAR_ERASE, cols);
        ftattr_fill(FTAMAP(i), FTATTR_ERASE, cols);
        memset(FTUMAP(i), 0, cols * sizeof(fturl_id));
    }
    if (cols > ft.cols)
    {
        for (i = 0; i < ft.rows; i++)
        {
            ftchar_fill(FTCMAP(i) + ft.cols, FTCHAR_ERASE, cols - ft.cols);
            ftattr_fill(FTAMAP(i)+ft.cols, FTATTR_ERASE, cols-ft.cols);
            memset(FTUMAP(i)+ft.cols, 0, (cols - ft.cols) * sizeof(fturl_id));
        }
    }

    if (ft.rows != rows || ft.cols != cols)
    {
        ft.rows = rows;
        ft.cols = cols;
        redrawwin();
    }

    ft.x = ranged(ft.x, 0, ft.cols-1);
    ft.y = ranged(ft.y, 0, ft.rows-1);

    return dirty;
}

// attributes

ftattr
attrget(void)
{
    return ft.attr;
}

void
attrset(ftattr attr)
{
    ft.attr = attr;
}

void
attrsetfg(ftattr attr)
{
    ft.attr &= (~FTATTR_FGMASK);
    ft.attr |= ((attr & FTATTR_FGMASK) << FTATTR_FGSHIFT);
}

void
attrsetbg(ftattr attr)
{
    ft.attr &= (~FTATTR_BGMASK);
    ft.attr |= ((attr & FTATTR_FGMASK) << FTATTR_BGSHIFT);
}

// clear

void
clrscr(void)
{
    int r;
    for (r = 0; r < ft.rows; r++)
        ftchar_fill(FTCMAP(r), FTCHAR_ERASE, ft.cols);
    for (r = 0; r < ft.rows; r++)
        ftattr_fill(FTAMAP(r), FTATTR_ERASE, ft.cols);
    for (r = 0; r < ft.rows; r++)
        memset(FTUMAP(r), 0, ft.cols * sizeof(fturl_id));
    fterm_markdirty();
}

void
clear(void)
{
    clrscr();
    move(0,0);
}

static inline void out_ftchar(ftchar c);

static inline void
fterm_reset_mb(void)
{
    if (mb_pending(&ft.mb)) {
        mb_reset(&ft.mb);
        out_ftchar(FTCHAR_INVALID_DBCS);
    }
}

void
clrtoeol(void)
{
    ft.y = ranged(ft.y, 0, ft.rows-1);
    if (ft.x < 0)
        ft.x = 0;
    fterm_reset_mb();
    // Past the last column (no auto wrap): nothing to clear.
    if (ft.x >= ft.cols)
        return;
    if (ft.x > 0 && FTCHAR_ISTRAILING(FTC))
        FTCROW[ft.x - 1] = FTCHAR_INVALID_DBCS;
    ftchar_fill(FTPC, FTCHAR_ERASE, ft.cols - ft.x);
    ftattr_fill(FTPA, FTATTR_ERASE, ft.cols - ft.x);
    memset(FTPU, 0, (ft.cols - ft.x) * sizeof(fturl_id));
    fterm_markdirty();
}

void
clrtobeg(void)
{
    ft.x = ranged(ft.x, 0, ft.cols-1);
    ft.y = ranged(ft.y, 0, ft.rows-1);
    fterm_reset_mb();
    if (ft.x + 1 < ft.cols && FTDBCS_ISLEAD(FTC))
        FTCROW[ft.x + 1] = FTCHAR_INVALID_DBCS;
    ftchar_fill(FTCROW, FTCHAR_ERASE, ft.x + 1);
    ftattr_fill(FTAROW, FTATTR_ERASE, ft.x+1);
    memset(FTUROW, 0, (ft.x + 1) * sizeof(fturl_id));
    fterm_markdirty();
}

void
clrcurrline(void)
{
    ft.y = ranged(ft.y, 0, ft.rows-1);
    ftchar_fill(FTCROW, FTCHAR_ERASE, ft.cols);
    ftattr_fill(FTAROW, FTATTR_ERASE, ft.cols);
    memset(FTUROW, 0, ft.cols * sizeof(fturl_id));
    fterm_markdirty();
}

void
clrtoln(int line)
{
    if (line <= ft.y)
        return;
    clrregion(ft.y, line-1);
}

void
clrregion(int r1, int r2)
{
    // bi-direction
    if (r1 > r2)
    {
        int r = r1;
        r1 = r2; r2 = r;
    }

    // check r1, r2 range
    r1 = ranged(r1, 0, ft.rows-1);
    r2 = ranged(r2, 0, ft.rows-1);

    for (; r1 <= r2; r1++)
    {
        ftchar_fill(FTCMAP(r1), FTCHAR_ERASE, ft.cols);
        ftattr_fill(FTAMAP(r1), FTATTR_ERASE, ft.cols);
        memset(FTUMAP(r1), 0, ft.cols * sizeof(fturl_id));
    }
    fterm_markdirty();
}

void
clrtobot(void)
{
    clrtoeol();
    clrregion(ft.y+1, ft.rows-1);
}

void
clrtohome(void)
{
    clrtobeg();
    clrregion(ft.y-1, 0);
}

void newwin (int nlines, int ncols, int y, int x)
{
    int oy, ox;
    // check range

    x = ranged(x, 0, ft.cols-1);
    y = ranged(y, 0, ft.rows-1);
    ncols  = ranged(x+ncols-1,  x, ft.cols-1);
    nlines = ranged(y+nlines-1, y, ft.rows-1);
    ncols = ncols - x + 1;
    nlines= nlines- y + 1;

    if (nlines <= 0 || ncols <= 0)
        return;
    getyx(&oy, &ox);

    while (nlines-- > 0)
    {
        move(y++, x);
        // use prepare_str to erase character
        fterm_prepare_str(ncols);
        // memset(FTAMAP(y)+x, ft.attr, ncols);
        // memset(FTCMAP(y)+x, FTCHAR_ERASE, ncols);
    }
    move(oy, ox);
}

// dirty and flushing

void
redrawwin(void)
{
    // flip page
    fterm_flippage();
    clrscr();

    // clear raw terminal
    fterm_rawclear();

    // flip page again
    fterm_flippage();

    // mark for refresh.
    fterm_markdirty();
}

int
typeahead(int fd)
{
    switch(fd)
    {
        case TYPEAHEAD_NONE:
            ft.typeahead = 0;
            break;
        case TYPEAHEAD_STDIN:
            ft.typeahead = 1;
            break;
        default: // shall never reach here
            assert(NULL);
            break;
    }
    return 0;
}

void
refresh(void)
{
    // prevent passive update
    if(ft.typeahead && fterm_typeahead())
        return;
    doupdate();
}

static inline void
fterm_rawchar(ftchar c)
{
    if (FTCHAR_ISTRAILING(c))
        return;
    if (c < 0x80) {
        fterm_rawc(c);
        return;
    }
    mb_ctx ctx;
    int len = mb_from_char(&ctx, c);
    for (int i = 0; i < len; i++)
        fterm_rawc(ctx.buf[i]);
}

void
doupdate(void)
{
    int y, x;
    char touched = 0;

    if (!ft.dirty)
    {
        fterm_rawcursor();
        fterm_rawflush();
        return;
    }
    fterm_rawbegin();

#ifdef _WIN32

    assert(ft.rows == coordBufSize.Y);
    assert(ft.cols == coordBufSize.X);

    for (y = 0; y < ft.rows; y++)
    {
        for (x = 0; x < ft.cols; x++)
        {
            WORD xAttr = fterm_resolve_attr(FTAMAP(y)[x]), xxAttr;
            // w32 attribute: bit swap (0,2) and (4, 6)
            xxAttr = (xAttr & 0x2A) | ((xAttr & FTATTR_BLINK) ? 0x80 : 0);
            if (xAttr & 0x01) xxAttr |= 0x04;
            if (xAttr & 0x04) xxAttr |= 0x01;
            if (xAttr & 0x10) xxAttr |= 0x40;
            if (xAttr & 0x40) xxAttr |= 0x10;

            winbuf[y*ft.cols + x].Attributes= xxAttr;
            winbuf[y*ft.cols + x].Char.AsciiChar = FTCMAP(y)[x];
        }
    }
    WriteConsoleOutputA(hStdout, winbuf, coordBufSize, coordBufCoord, &winrect);

#else // !_WIN32

    // if scroll, do it first
    if (ft.scroll)
        fterm_rawscroll(ft.scroll);

    // calculate and optimize dirty
    for (y = 0; y < ft.rows; y++)
    {
        ftchar FTD[FTSZ_MAX_COL + 1];
        ftchar FTDC[FTSZ_MAX_COL + 1];
        int len = ft.cols, ds = 0, derase = 0;
        char dbcs = 0, odbcs = 0; // 0: none, 1: lead, 2: tail

        // reset dirty and display map
        memset(FTD, 0,          ft.cols * sizeof(ftchar));
        memcpy(FTDC,FTCMAP(y),  ft.cols * sizeof(ftchar));

        // first run: character diff
        for (x = 0; x < len; x++)
        {
            // build base dirty information
            if (FTCMAP(y)[x] != FTOCMAP(y)[x])
                FTD[x] |= FTDIRTY_CHAR, ds++;
            if (FTAMAP(y)[x] != FTOAMAP(y)[x])
                FTD[x] |= FTDIRTY_ATTR, ds++;
            if (FTUMAP(y)[x] != FTOUMAP(y)[x])
                FTD[x] |= FTDIRTY_ATTR, ds++;

            // determine DBCS status
            if (dbcs == 1 && !FTCHAR_ISTRAILING(FTCMAP(y)[x]))
            {
                FTD[x-1] |= FTDIRTY_CHAR;
                ds++;
                dbcs = 0;
            }
            if (dbcs == 1)
            {
#ifdef FTCONF_PREVENT_INVALID_DBCS
                switch(fterm_DBCS_Big5(FTCMAP(y)[x-1], FTCMAP(y)[x]))
                {
                    case FTDBCS_SAFE:
                        // safe to print
                        FTD[x-1] &= ~FTDIRTY_INVALID_DBCS;
                        FTDC[x-1] = FTCMAP(y)[x-1];
                        break;

                    case FTDBCS_UNSAFE:
                        // ok to print, but need to rawmove.
                        FTD[x-1] &= ~FTDIRTY_INVALID_DBCS;
                        FTDC[x-1] = FTCMAP(y)[x-1];
                        if (FTD[x] || FTD[x-1])
                        {
                            FTD[x-1] |= FTDIRTY_CHAR;
#ifdef FTCONF_CLEAR_UNSAFE_DBCS
                            FTD[x-1] |= FTDIRTY_CLEAR_DBCS;
#endif
                            FTD[x]   |= FTDIRTY_RAWMOVE;
                        }
                        break;

                    case FTDBCS_INVALID:
                        // only SBCS safe characters can be print.
                        if (MB_IS_BIG5 && FTDBCS_ISSBCSPRINT(FTCMAP(y)[x-1] & 0xFF))
                        {
                            FTDC[x] = FTCMAP(y)[x-1] & 0xFF;
                        }
                        else if (!FTDBCS_ISSBCSPRINT(FTCMAP(y)[x]))
                        {
                            FTD[x] |= FTDIRTY_INVALID_DBCS;
                            FTDC[x] = FTCHAR_INVALID_DBCS;
                        }
                        break;
                }
#endif // FTCONF_PREVENT_INVALID_DBCS

                dbcs  = 2;
                // TAIL: dirty prev and me if any is dirty.
                if (FTD[x] || FTD[x-1])
                {
                    FTD[x]  |= FTDIRTY_DBCS;
                    FTD[x-1]|= FTDIRTY_CHAR;
                }
            }
            else if (FTDBCS_ISLEAD(FTCMAP(y)[x]))
            {
                // LEAD: clear dirty when tail was found.
                dbcs  = 1;
#ifdef FTCONF_PREVENT_INVALID_DBCS
                FTD[x] |= FTDIRTY_INVALID_DBCS;
                FTDC[x] = FTCHAR_INVALID_DBCS;
#endif // FTCONF_PREVENT_INVALID_DBCS
            }
            else
            {
                // NON-DBCS
                dbcs  = 0;
#ifdef FTCONF_PREVENT_INVALID_DBCS
                if (FTCHAR_ISTRAILING(FTCMAP(y)[x]) ||
                    (MB_IS_BIG5 && FTCMAP(y)[x] >= 0x80))
                {
                    FTD[x] |= FTDIRTY_INVALID_DBCS | FTDIRTY_CHAR;
                    FTDC[x] = FTCHAR_INVALID_DBCS;
                    ds++;
                }
#endif // FTCONF_PREVENT_INVALID_DBCS
            }

            if (odbcs == 1 && !FTCHAR_ISTRAILING(FTOCMAP(y)[x]))
            {
                odbcs = 0;
            }
            if (odbcs == 1)
            {
                // TAIL: dirty prev and me if any is dirty.
                odbcs  = 2;
                if (FTD[x] || FTD[x-1])
                {
                    FTD[x]  |= FTDIRTY_CHAR;
                    FTD[x-1]|= FTDIRTY_CHAR;
                }
            }
            else if (FTDBCS_ISLEAD(FTOCMAP(y)[x]))
            {
                // LEAD: dirty next?
                odbcs  = 1;
            }
            else
            {
                odbcs = 0;
            }
        }

#ifndef DBG_SHOW_DIRTY
        if (!ds)
            continue;
#endif // DBG_SHOW_DIRTY

        // Optimization: calculate ERASE section
        // TODO ERASE takes 3 bytes (ESC [ K), so enable only if derase >= 3?
        // TODO ERASE then print can avoid lots of space, optimize in future.
        for (x = ft.cols - 1; x >= 0; x--)
            if (FTCMAP(y)[x] != FTCHAR_ERASE ||
                FTAMAP(y)[x] != FTATTR_ERASE ||
                FTUMAP(y)[x] != 0)
                break;
            else if (FTD[x])
                derase++;

        len = x+1;

        for (x = 0; x < len; x++)
        {
#ifndef DBG_SHOW_DIRTY
            if (!FTD[x])
                continue;
#endif // !DBG_SHOW_DIRTY

            // Optimization: re-print or move?
#ifndef DBG_DISABLE_REPRINT
            while (ft.ry == y && x > ft.rx && abs(x-ft.rx) < FTMV_COST)
            {
                int i;
                // Special case: we may be in position of DBCS tail...
                // Inside a refresh() loop, this will never happen.
                // However it may occur for the first print entering refresh.
                // So enable only space if this is the first run (!touched).

                // if we don't need to change attributes,
                // just print remaining characters
                if (FTCHAR_ISTRAILING(FTDC[ft.rx]) || FTDBCS_ISLEAD(FTDC[x - 1]))
                    break;
                for (i = ft.rx; i < x; i++)
                {
                    if (FTUMAP(y)[i] != ft.rurl)
                        break;
                    if (FTDBCS_ISLEAD(FTDC[i]) &&
                        fterm_DBCS_Big5(FTDC[i], FTCHAR_TRAILING) != FTDBCS_SAFE)
                        break;
                    // if same attribute, simply accept.
                    if (fterm_resolve_attr(FTAMAP(y)[i]) == fterm_resolve_attr(ft.rattr) &&
                        FTUMAP(y)[i] == ft.rurl && touched)
                        continue;
                    // XXX spaces may accept compatible BG/attributes,
                    // but that will also change cached attribute.
                    if (!FTCHAR_ISBLANK(FTCMAP(y)[i]))
                        break;
                    if (!fterm_space_compatible(FTAMAP(y)[i], ft.rattr))
                        break;
                    if (FTUMAP(y)[i] != ft.rurl)
                        break;
                }
                if (i != x)
                    break;

                // safe to print all!
                // printf("[re-print %d chars]", i-ft.rx);

#ifdef DBG_SHOW_REPRINT
                // reverse to hint this is a re-print
                fterm_rawattr(FTATTR_MAKE(0, 7) | FTATTR_BOLD);
#endif // DBG_SHOW_REPRINT

                for (i = ft.rx; i < x; i++)
                {
                    fterm_rawurl(FTUMAP(y)[i]);
                    fterm_rawchar(FTDC[i]);
                    FTAMAP(y)[i] = FTOAMAP(y)[i]; // spaces may change attr...
                    FTUMAP(y)[i] = FTOUMAP(y)[i];
                    ft.rx++;
                    if (i + 1 >= len || FTUMAP(y)[i+1] != FTUMAP(y)[i])
                        fterm_rawurl(i + 1 < ft.cols ? FTUMAP(y)[i+1] : 0);
                }

                break;
            }
#endif // !DBG_DISABLE_REPRINT

            if (y != ft.ry || x != ft.rx)
                fterm_rawmove_opt(y, x);

            // SGR66
            int output_sgr66 = 0;
            if (FT_IS_UTF8)
            {
                if (FTCONF_UTF8_OUTPUT_SGR66)
                    output_sgr66 = 1;
            } else if (FTCONF_DBCS_OUTPUT_SGR66) {
                    output_sgr66 = 1;
            }

            int split_big5_dbcs = (MB_IS_BIG5 && !(FT_IS_UTF8 || FT_DBCS_NOINTRESC || output_sgr66));
            if ((FTD[x] & FTDIRTY_DBCS) &&
                (!split_big5_dbcs || (x > 0 && FTAMAP(y)[x] == FTAMAP(y)[x-1])))
            {
                // prevent changing attributes inside DBCS
            } else {
                ftattr attr = FTAMAP(y)[x];
#ifdef DBG_SHOW_DIRTY
                if (FTD[x])
                    attr |= FTATTR_BOLD;
                else
                    attr &= ~FTATTR_BOLD;
#endif // DBG_SHOW_DIRTY
                if (FTD[x] & FTDIRTY_CLEAR_DBCS) {
                    fterm_rawattr(attr);
                    if (x + 1 < len && FTAMAP(y)[x+1] != attr) {
                        fterm_rawc(' ');
                        fterm_rawattr(FTAMAP(y)[x+1]);
                        fterm_rawc(' ');
                    } else {
                        fterm_rawc(' ');
                        fterm_rawc(' ');
                    }
                    ft.rx += 2;
                    fterm_rawmove(y, x);
                    fterm_rawattr(attr);
                } else {
                    fterm_rawattr(attr);
                }
                if (x + 1 < len && (FTD[x+1] & FTDIRTY_DBCS) && output_sgr66)
                {
                    fterm_rawattr_half(FTAMAP(y)[x+1]);
                }
            }

            // Sync raw URL with cell's URL
            fterm_rawurl(FTUMAP(y)[x]);

            if (split_big5_dbcs && x + 1 < len && (FTD[x+1] & FTDIRTY_DBCS) &&
                FTAMAP(y)[x+1] != FTAMAP(y)[x] && FTDC[x] >= 0x0100 && !FTCHAR_ISTRAILING(FTDC[x]))
            {
                fterm_rawc((FTDC[x] >> 8) & 0xFF);
            }
            else if (split_big5_dbcs && (FTD[x] & FTDIRTY_DBCS) &&
                     x > 0 && FTAMAP(y)[x] != FTAMAP(y)[x-1] &&
                     FTDC[x-1] >= 0x0100 && FTCHAR_ISTRAILING(FTDC[x]))
            {
                fterm_rawc(FTDC[x-1] & 0xFF);
            }
            else
            {
#ifdef PFTERM_DISABLE_HIDDEN_MESSAGE
                // Disable hidden message, only if current and previous chars are
                // not DBCS chars.  Current dirty format: [CHAR][DBCS]
                ftattr rattr = fterm_resolve_attr(FTAMAP(y)[x]);
                if (FTATTR_GETFG(rattr) == FTATTR_GETBG(rattr) &&
                    !(rattr & FTATTR_BOLD) &&
                    !(FTD[x] & FTDIRTY_DBCS) &&
                    !(x + 1 < len && (FTD[x+1] & FTDIRTY_DBCS)))
                    fterm_rawc(' ');
                else
                    fterm_rawchar(FTDC[x]);
#else
                fterm_rawchar(FTDC[x]);
#endif
            }
            ft.rx++;
            touched = 1;

            if (x + 1 >= len || FTUMAP(y)[x+1] != FTUMAP(y)[x])
                fterm_rawurl(x + 1 < ft.cols ? FTUMAP(y)[x+1] : 0);

            if (FTD[x] & FTDIRTY_RAWMOVE)
            {
                fterm_rawcmd2(ft.ry+1, ft.rx+1, 1, 'H');
            }
        }

        if (derase)
        {
            fterm_rawurl(0);
            fterm_rawmove_opt(y, len);
            fterm_rawclreol();
        }
    }

#endif // !_WIN32

    fterm_rawurl(0);
    fterm_rawcursor();
    fterm_rawend();
    fterm_dupe2bk();
    ft.dirty = 0;
}

// cursor management

void
getyx(int *y, int *x)
{
    if (y)
        *y = ft.y;
    if (x)
        *x = ft.x;
}

void
getmaxyx(int *y, int *x)
{
    if (y)
        *y = ft.rows;
    if (x)
        *x = ft.cols;
}

void
move(int y, int x)
{
    ft.has_half_attr = 0;
    fterm_reset_mb();
    ft.y = ranged(y, 0, ft.rows-1);
    ft.x = ranged(x, 0, ft.cols-1);
}

// scrolling

void
scrl(int rows)
{
    if (!rows)
        return;
    rows = ranged(rows, -ft.rows, ft.rows);
    if (rows > 0)
    {
        for (; rows > 0; rows--)
            scroll();
    } else {
        for (; rows < 0; rows++)
            rscroll();
    }
}

void
scroll()
{
    // scroll up
    int y;
    uint16_t r0 = ft.rmap[ft.mi][0], or0 = ft.rmap[1-ft.mi][0];

    // prevent mixing buffered scroll up+down
    if (ft.scroll < 0)
        fterm_rawscroll(ft.scroll);

    // smart scroll: move row indices
    for (y = 0; y < ft.rows-1; y++)
    {
        ft.rmap[ft.mi][y] = ft.rmap[ft.mi][y+1];
        ft.rmap[1-ft.mi][y] = ft.rmap[1-ft.mi][y+1];
    }
    ft.rmap[ft.mi][y] = r0;
    ft.rmap[1-ft.mi][y] = or0;

    // XXX also clear backup buffer
    // must carefully consider if up then down scrolling.
    fterm_flippage();
    clrregion(ft.rows-1, ft.rows-1);
    fterm_flippage();
    clrregion(ft.rows-1, ft.rows-1);

    ft.scroll ++;
    // fterm_markdirty(); // should be already dirty
}

void
rscroll()
{
    // scroll down
    int y;
    uint16_t r0 = ft.rmap[ft.mi][ft.rows-1], or0 = ft.rmap[1-ft.mi][ft.rows-1];

    // prevent mixing buffered scroll up+down
    if (ft.scroll > 0)
        fterm_rawscroll(ft.scroll);

    // smart scroll: move row indices
    for (y = ft.rows -1; y > 0; y--)
    {
        ft.rmap[ft.mi][y] = ft.rmap[ft.mi][y-1];
        ft.rmap[1-ft.mi][y] = ft.rmap[1-ft.mi][y-1];
    }
    ft.rmap[ft.mi][y] = r0;
    ft.rmap[1-ft.mi][y] = or0;

    // XXX also clear backup buffer
    // must carefully consider if up then down scrolling.
    fterm_flippage();
    clrregion(0, 0);
    fterm_flippage();
    clrregion(0, 0);

    ft.scroll --;
    // fterm_markdirty(); // should be already dirty
}

// output

void
addch (unsigned char c)
{
    outc(c);
}

void
addstr (const char *s)
{
    outs(s);
}

void
addnstr(const char *s, int n)
{
    outns(s, n);
}

void
addstring(const char *s)
{
    outstr(s);
}

void
outs(const char *s)
{
    if (!s)
        return;
    while (*s)
        outc(*s++);
}

void
outns(const char *s, int n)
{
    if (!s)
        return;
    while (*s && n-- > 0)
        outc(*s++);
}

void
outstr(const char *str)
{
    if (!str)
    {
        fterm_prepare_str(0);
        return;
    }

    // calculate real length of str (stripping escapes)
    // TODO only print by the returned size

    fterm_prepare_str(fterm_strdlen(str));

    outs(str);

    // maybe the source string itself is broken...
    // basically this check should be done by clients, not term library.
#if 0
    {
        int isdbcs = 0;
        while (*str)
        {
            if (isdbcs == 1) isdbcs = 2;
            else if (FTDBCS_ISLEAD(*str)) isdbcs = 1;
            else isdbcs = 0;
            str++;
        }

        if (isdbcs == 1) // incomplete string!
            outs("\b?");
    }
#endif
}

static inline __attribute__((always_inline)) void
out_ftchar(ftchar c)
{
    if (!FTCONF_AUTO_WRAP)
    {
        if (ft.x >= ft.cols)
            return;
    }
    else
    {
        assert(ft.x >= 0 && ft.x < ft.cols);
    }
    if (ft.x < 0)
        ft.x = 0;

    if (FTCONF_USE_DBCS_SGR66 && ft.has_half_attr)
    {
        FTA = ft.half_attr;
        ft.has_half_attr = 0;
    }
    else
    {
#ifdef FTATTR_TRANSPARENT
        if (ft.attr != FTATTR_TRANSPARENT)
#endif // FTATTR_TRANSPARENT
            FTA = ft.attr;
    }

    if (ft.x > 0 && !FTCHAR_ISTRAILING(c) && FTCHAR_ISTRAILING(FTC))
        FTCROW[ft.x - 1] = FTCHAR_INVALID_DBCS;
    if (ft.x + 1 < ft.cols && FTDBCS_ISLEAD(FTC))
        FTCROW[ft.x + 1] = FTCHAR_INVALID_DBCS;

    // normal characters
    FTC = c;
    FTU = ft.url;

    ft.x++;
    if (FTCONF_AUTO_WRAP)
    {
        // XXX allow x == ft.cols?
        if (ft.x >= ft.cols)
        {
            ft.x = 0;
            ft.y++;
            while (ft.y >= ft.rows)
            {
                // XXX scroll at next dirty?
                // screen.c ignored such scroll.
                // scroll();
                ft.y--;
            }
        }
    }
}

static void
out_mbchar(void)
{
    int ch = mb_get_char(&ft.mb);
    int w = mb_char_width(ch);
    if (w <= 0)
        return;

    if (!FTCONF_AUTO_WRAP)
    {
        if (ft.x >= ft.cols)
            return;

        if (w >= 2 && ft.x + w > ft.cols)
        {
            for (int i = 0; i < w; i++)
                out_ftchar(FTCHAR_INVALID_DBCS);
            return;
        }
    }

    if (w == 1)
    {
        out_ftchar((ftchar)(ch < 0xFFFE ? ch : '?'));
        return;
    }
    if (w >= 2)
    {
        ftattr saved_attr = ft.attr;
        ft.attr = ft.mb_attr;
        out_ftchar((ftchar)(ch < 0xFFFE ? ch : 0xFFFD));
        ft.attr = saved_attr;
        if (ft.x > 0)
            out_ftchar((ftchar)FTCHAR_TRAILING);
    }
}

void
outc(unsigned char c)
{
    // 0xFF is invalid for most cases (even DBCS),
    if (c == 0xFF || c == 0x00)
        return;

    fterm_markdirty();

    if (ft.in_osc)
    {
        if (c == '\r' || c == '\n')
        {
            ft.in_osc = 0;
            ft.sz_osc = 0;
            ft.osc_saw_esc = 0;
            // fall through to handle newline
        }
        else if (c == '\x07')
        {
            ft.osc_buf[ft.sz_osc] = '\0';
            fterm_exec_osc(ft.osc_buf);
            ft.in_osc = 0;
            ft.sz_osc = 0;
            ft.osc_saw_esc = 0;
            return;
        }
        else if (c == ESC_CHR)
        {
            ft.osc_saw_esc = 1;
            return;
        }
        else if (ft.osc_saw_esc)
        {
            if (c == '\\')
            {
                ft.osc_buf[ft.sz_osc] = '\0';
                fterm_exec_osc(ft.osc_buf);
                ft.in_osc = 0;
                ft.sz_osc = 0;
                ft.osc_saw_esc = 0;
                return;
            }
            ft.osc_saw_esc = 0;
            if (ft.sz_osc < (int)sizeof(ft.osc_buf) - 2)
                ft.osc_buf[ft.sz_osc++] = ESC_CHR;
        }

        if (ft.sz_osc < (int)sizeof(ft.osc_buf) - 1)
            ft.osc_buf[ft.sz_osc++] = c;
        return;
    }

    if (ft.szcmd)
    {
        // collecting commands
        if (ft.szcmd == 1 && c == ']')
        {
            ft.in_osc = 1;
            ft.sz_osc = 0;
            ft.szcmd = 0;
            ft.osc_saw_esc = 0;
            return;
        }

        ft.cmd[ft.szcmd++] = c;

        if ((ft.szcmd == 2 && c == '[') ||
            (ANSI_IS_PARAM(c) && ft.szcmd < FTCMD_MAXLEN))
            return;

        // process as command
        fterm_exec();
        ft.szcmd = 0;
        return;
    }

    if (c == ESC_CHR)
    {
        // start of escaped commands
        ft.cmd[ft.szcmd++] = c;
        return;
    }

    if (isascii(c) && iscntrl(c))
    {
        ft.has_half_attr = 0;
        fterm_reset_mb();
        switch (c)
        {
        case '\t': {
            if (!FTCONF_AUTO_WRAP && ft.x >= ft.cols)
                return;
            // tab: move by 8, and erase the moved range
            int x = ft.x + (8 - (ft.x % 8));
            x = ranged(x, 0, ft.cols - 1);
            // erase the characters between
            if (x > ft.x)
            {
                if (ft.x > 0 && FTCHAR_ISTRAILING(FTCROW[ft.x]))
                    FTCROW[ft.x - 1] = FTCHAR_INVALID_DBCS;
                if (x < ft.cols && FTCHAR_ISTRAILING(FTCROW[x]))
                    FTCROW[x] = FTCHAR_INVALID_DBCS;
                ftchar_fill(FTCROW + ft.x, FTCHAR_ERASE, x - ft.x);
                ftattr_fill(FTAROW + ft.x, ft.attr, x - ft.x);
                fturl_fill(FTUROW + ft.x, ft.url, x - ft.x);
            }
            ft.x = x;
            return;
        }
        case '\b':
            ft.x = ranged(ft.x - 1, 0, ft.cols - 1);
            return;
        case '\r':
        case '\n':
            // new line: cursor movement, and do not print anything
            // XXX old screen.c also calls clrtoeol() for newlins.
            clrtoeol();
            ft.x = 0;
            ft.y++;
            while (ft.y >= ft.rows)
            {
                // XXX scroll at next dirty?
                // screen.c ignored such scroll.
                // scroll();
                ft.y--;
            }
            return;
        default:
            // unknown control characters: ignore
            return;
        }
    }

    if (!mb_pending(&ft.mb) && isascii(c))
    {
        out_ftchar(c);
        return;
    }

    int was_pending = mb_pending(&ft.mb);
    if (!was_pending)
        ft.mb_attr = ft.attr;

    while (1)
    {
        if (mb_add_byte(&ft.mb, c))
        {
            out_mbchar();
            return;
        }
        if (!mb_is_error(&ft.mb))
            return;

        out_ftchar(FTCHAR_INVALID_DBCS);
        mb_reset(&ft.mb);
        if (!was_pending)
            return;

        was_pending = 0;
        ft.mb_attr = ft.attr;
    }
}

// readback
static inline int
ftchar_to_mb(ftchar ch, char *buf)
{
    if (FTCHAR_ISTRAILING(ch))
        return 0;
    mb_ctx ctx;
    mb_from_char(&ctx, ch);
    return mb_to_str(&ctx, buf);
}

int
instr       (char *str)
{
    int x = ft.cols -1;
    *str = 0;
    if (ft.y < 0 || ft.y >= ft.rows || ft.x < 0 || ft.x >= ft.cols)
        return 0;

    // determine stopping location
    while (x >= ft.x && FTCROW[x] == FTCHAR_ERASE)
        x--;
    if (x < ft.x) return 0;
    int i, len = 0;
    for (i = ft.x; i <= x; i++) {
        char mb[5];
        int mblen = ftchar_to_mb(FTCROW[i], mb);
        if (mblen > 0) {
            memcpy(str + len, mb, mblen);
            len += mblen;
        }
    }
    str[len] = 0;
    return len;
}

int
innstr      (char *str, int n)
{
    int on = n;
    int x = ranged(ft.x + n-1, 0, ft.cols-1);
    *str = 0;
    n = x - ft.x+1;
    if (on < 1 || ft.y < 0 || ft.y >= ft.rows || ft.x < 0 || ft.x >= ft.cols)
        return 0;

    // determine stopping location
    while (x >= ft.x && FTCROW[x] == FTCHAR_ERASE)
        x--;
    if (x < ft.x) return 0;
    int i, len = 0;
    for (i = ft.x; i <= x && len < on - 1; i++) {
        char mb[5];
        int mblen = ftchar_to_mb(FTCROW[i], mb);
        if (mblen > 0) {
            if (len + mblen >= on)
                break;
            memcpy(str + len, mb, mblen);
            len += mblen;
        }
    }
    str[len] = 0;
    return len;
}

int
inansistr   (char *str, int n)
{
    int x = ft.cols -1, i = 0, szTrail = 0;
    char *ostr = str;
    char cmd[FTATTR_MINCMD*2] = "";

    ftattr a = FTATTR_DEFAULT;
    *str = 0;
    if (ft.y < 0 || ft.y >= ft.rows || ft.x < 0 || ft.x >= ft.cols)
        return 0;

    if (n < 1)
        return 0;
    n--; // preserve last zero

    // determine stopping location
    while (x >= ft.x && FTCROW[x] == FTCHAR_ERASE && FTAROW[x] == FTATTR_ERASE)
        x--;

    // retrieve [rt.x, x]
    if (x < ft.x) return 0;

    // preserve some bytes if last attribute is not FTATTR_DEFAULT
    for (i = ft.x; n > szTrail && i <= x; i++)
    {
        ftchar ch = FTCROW[i];
        if (FTCHAR_ISTRAILING(ch))
            continue;

        *str = 0;

        if (a != FTAROW[i])
        {
            fterm_chattr(cmd, a, FTAROW[i]);
            a = FTAROW[i];

            if (a != FTATTR_DEFAULT)
                szTrail = 3; // ESC [ m
            else
                szTrail = 0;

            if ((int)strlen(cmd) >= n - szTrail)
                break;

            strcpy(str, cmd);
            n -= strlen(cmd);
            str += strlen(cmd);
        }

        // n should > szTrail
        char mb[5];
        int mblen = ftchar_to_mb(ch, mb);
        if (n < szTrail + mblen)
            break;
        memcpy(str, mb, mblen);
        str += mblen;
        n -= mblen;
    }

    if (szTrail && n >= szTrail)
    {
        *str++ = ESC_CHR; *str++ = '['; *str++ = 'm';
    }

    *str = 0;
    return (str - ostr);
}

// internal core of piaip's flat-term

void
fterm_flippage (void)
{
    // we have only 2 pages now.
    ft.mi = 1 - ft.mi;
}

#ifndef fterm_markdirty
void
fterm_markdirty (void)
{
    ft.dirty = 1;
}
#endif

void fterm_dupe2bk(void)
{
    int r = 0;

    for (r = 0; r < ft.rows; r++)
    {
        memcpy(FTOCMAP(r), FTCMAP(r), ft.cols * sizeof(ftchar));
        memcpy(FTOAMAP(r), FTAMAP(r), ft.cols * sizeof(ftattr));
        memcpy(FTOUMAP(r), FTUMAP(r), ft.cols * sizeof(fturl_id));
    }
}

int
fterm_DBCS_Big5(ftchar c1, ftchar c2)
{
    if (!FTDBCS_ISLEAD(c1) || !FTCHAR_ISTRAILING(c2))
        return FTDBCS_INVALID;
    if (MB_IS_UTF8)
        return is_cjk_ambiguous(c1) ? FTDBCS_UNSAFE : FTDBCS_SAFE;
    // ref: http://www.cns11643.gov.tw/web/word/big5/index.html
    // High byte: 0xA1-0xFE, 0x8E-0xA0, 0x81-0x8D
    // Low  byte: 0x40-0x7E, 0xA1-0xFE
    // C1:  0x80-0x9F
    unsigned char b1 = (c1 >> 8) & 0xFF;
    unsigned char b2 = c1 & 0xFF;
#ifdef FT_DBCS_BIG5
    FT_DBCS_BIG5(b1, b2);
#endif
    if (!big5_is_valid_lead(b1) || !big5_is_valid_trail(b2))
        return FTDBCS_INVALID;
    if (b1 >= 0x80 && b1 <= 0xA0)
        return FTDBCS_UNSAFE;
    return FTDBCS_SAFE;
}

int
fterm_prepare_str(int len)
{
    // clear and make (cursor, +len) as DBCS-ready.
    int x = ranged(ft.x, 0, ft.cols-1);
    int y = ranged(ft.y, 0, ft.rows-1);
    int dbcs = 0, sdbcs = 0;

    // TODO what if x+len is outside range?

    // check if (x,y) is in valid range
    if (x != ft.x || y != ft.y)
        return -1;

    len = ranged(x+len, x, ft.cols);

    for (x = 0; x < len; x++)
    {
        // determine DBCS status
        if (dbcs == 1)
            dbcs = 2; // TAIL
        else if (FTDBCS_ISLEAD(FTCROW[x]))
            dbcs = 1; // LEAD
        else
            dbcs = 0;
        if (x == ft.x) sdbcs = dbcs;
    }

    x = ft.x;
    // fix start and end
    if(sdbcs == 2 && x > 0) // TAIL, remove word
        x--;
    if (dbcs == 1 && len < ft.cols) // LEAD, remove word
        len ++;
    len = ranged(len, 0, ft.cols);
    len -= x;
    if (len < 0) len = 0;

    ftchar_fill(FTCROW + x, FTCHAR_ERASE, len);
    ftattr_fill(FTAROW + x, ft.attr, len);
    return len;
}


void
fterm_exec(void)
{
    ftchar cmd = ft.cmd[ft.szcmd-1];
    char    *p = (char*)ft.cmd + 2; // ESC [
    int n = -1, x = -1, y;

    ft.cmd[ft.szcmd] = 0;

    if (isdigit(*p))
    {
        n = atoi(p);

        while (*p && isdigit(*p))
            p++;

        if (*p == ';')
            p++;
        // p points to next param now
    }

    switch(cmd)
    {
        // Cursor Movement

    case 'A':   // CUU: CSI n A
    case 'B':   // CUD: CSI n B
    case 'C':   // CUF: CSI n C
    case 'D':   // CUB: CSI n D
        // Moves the cursor n (default 1) cells in the given direction.
        // If the cursor is already at the edge of the screen, this has no effect.
        if (n < 1)
            n = 1;
        getyx(&y, &x);
        if      (cmd == 'A') { y -= n; }
        else if (cmd == 'B') { y += n; }
        else if (cmd == 'C') { x += n; }
        else if (cmd == 'D') { x -= n; }
        move(y, x);
        break;

    case 'E':   // CNL: CSI n E
    case 'F':   // CPL: CSI n F
        // Moves cursor to beginning of the line
        // n (default 1) lines up/down (next/previous line).
        if (n < 1)
            n = 1;
        getyx(&y, &x);
        if      (cmd == 'E') { y -= n; }
        else if (cmd == 'F') { y += n; }
        move(y, 0);
        break;

    case 'G':   // CHA: CSI n G
        // Moves the cursor to column n.
        if (n < 1)
            n = 1;
        getyx(&y, &x);
        move(y, n-1);
        break;

    case 'H':   // CUP: CSI n ; m H
    case 'f':   // HVP: CSI n ; m f
        // Moves the cursor to row n, column m.
        // The values are 1-based, and default to 1 (top left corner) if omitted.
        // A sequence such as CSI ;5H is a synonym for CSI 1;5H as well as
        // CSI 17;H is the same as CSI 17H and CSI 17;1H
        y = n;
        if (y >= 0 && isdigit(*p))
            x = atoi((char*)p);
        if (y < 0) y = 1;
        if (x < 0) x = 1;
        move(y-1, x-1);
        break;

        // Clear

    case 'J':   // ED: CSI n J
        //  Clears part of the screen.
        // If n is zero (or missing), clear from cursor to end of screen.
        // If n is one, clear from cursor to beginning of the screen.
        // If n is two, clear entire screen
        if (n == 0 || n < 0)
            clrtobot();
        else if (n == 1)
            clrtohome();
        else if (n == 2)
        {
            clrregion(0, ft.rows-1);
        }
        break;

    case 'K':   // EL: CSI n K
        // Erases part of the line.
        // If n is zero (or missing), clear from cursor to the end of the line.
        // If n is one, clear from cursor to beginning of the line.
        // If n is two, clear entire line. Cursor position does not change.
        if (n == 0 || n < 0)
            clrtoeol();
        else if (n == 1)
            clrtobeg();
        else if (n == 2)
            clrcurrline();
        break;

    case 's':   // SCP: CSI s
        // Saves the cursor position.
        getyx(&ft.sy, &ft.sx);
        break;

    case 'u':   // RCP: CSI u
        // Restores the cursor position.
        move(ft.sy, ft.sx);
        break;

    case 'S':   // SU: CSI n S
        // Scroll whole page up by n (default 1) lines.
        // New lines are added at the bottom.
        if (n < 1)
            n = 1;
        scrl(n);
        break;

    case 'T':   // SD: CSI n T
        // Scroll whole page down by n (default 1) lines.
        // New lines are added at the top.
        if (n < 1)
            n = 1;
        scrl(-n);
        break;

    case 'm':   // SGR: CSI n [;k] m
        // Sets SGR (Select Graphic Rendition) parameters.
        // After CSI can be zero or more parameters separated with ;.
        // With no parameters, CSI m is treated as CSI 0 m (reset / normal),
        // which is typical of most of the ANSI codes.
        // ---------------------------------------------------------
        // SGR implementation:
        //  SGR 0 (reset/normal)        is supported.
        //  SGR 1 (intensity: bold)     is supported.
        //  SGR 2 (intensity: faint)    is not supported.
        //  SGR 3 (italic: on)          is not supported. (converted to inverse?)
        //  SGR 4 (underline: single)   is not supported.
        //  SGR 5 (blink: slow)         is supported.
        //  SGR 6 (blink: rapid)        is converted to (blink: slow)
        //  SGR 7 (image: negative)     is partially supported (not a really attribute).
        //  SGR 8 (conceal)             is not supported.
        //  SGR 21(underline: double)   is not supported.
        //  SGR 22(intensity: normal)   is supported.
        //  SGR 24(underline: none)     is not supported.
        //  SGR 25(blink: off)          is supported.
        //  SGR 27(image: positive)     is not supported.
        //  SGR 28(reveal)              is not supported.
        //  SGR 30-37 (FG)              is supported.
        //  SGR 39 (FG-reset)           is supported.
        //  SGR 40-47 (BG)              is supported.
        //  SGR 49 (BG-reset)           is supported.
        p = (char*)ft.cmd + 2; // ESC [
        for (;;)
        {
            if (isdigit(*p))
            {
                n = atoi(p);
                while (isdigit(*p)) p++;
            }
            else
            {
                n = 0;
            }

            if (n >= 30 && n <= 37)
            {
                // set foreground
                attrsetfg(n - 30);
            }
            else if (n >= 40 && n <= 47)
            {
                // set background
                attrsetbg(n - 40);
            }
            else switch(n)
            {
            case 0:
                attrset(FTATTR_DEFAULT);
                break;
            case 1:
                attrset(attrget() | FTATTR_BOLD);
                break;
            case 3:
                attrset(attrget() | FTATTR_ITALIC);
                break;
            case 4:
                attrset(attrget() | FTATTR_UNDERLINE);
                break;
            case 5:
            case 6:
                // 5 =slow and 6 = fast.
                attrset(attrget() | FTATTR_BLINK);
                break;
            case 7:
                attrset(attrget() | FTATTR_REVERSE);
                break;
            case 22:
                attrset(attrget() & ~FTATTR_BOLD);
                break;
            case 23:
                attrset(attrget() & ~FTATTR_ITALIC);
                break;
            case 24:
                attrset(attrget() & ~FTATTR_UNDERLINE);
                break;
            case 25:
                attrset(attrget() & ~FTATTR_BLINK);
                break;
            case 27:
                attrset(attrget() & ~FTATTR_REVERSE);
                break;
            case 39:
                attrsetfg(FTATTR_DEFAULT_FG);
                break;
            case 49:
                attrsetbg(FTATTR_DEFAULT_BG);
                break;
            case 66:
                if (FTCONF_USE_DBCS_SGR66) {
                    ft.half_attr = ft.attr;
                    ft.has_half_attr = 1;
                }
                break;
            }

            if (*p != ';')
                break;
            p++;
        }
        break;

    default:    // unknown command.
        break;
    }
}

int
fterm_chattr(char *s, ftattr oattr, ftattr nattr)
{
    ftattr
        fg, bg, bold, blink, underline, italic,
        ofg, obg, obold, oblink, ounderline, oitalic;
#ifdef FTCONF_ANSI_REVERSE
    ftattr reverse, oreverse;
#endif
    char lead = 1;

    oattr = fterm_resolve_attr(oattr);
    nattr = fterm_resolve_attr(nattr);

    if (oattr == nattr)
        return 0;

    *s++ = ESC_CHR;
    *s++ = '[';

    // optimization: reset as default
    if (nattr == FTATTR_DEFAULT)
    {
        *s++ = 'm';
        *s++ = 0;
        return 1;
    }

    fg = FTATTR_GETFG(nattr);
    bg = FTATTR_GETBG(nattr);
    bold      = (nattr & FTATTR_BOLD)      ? 1 : 0;
    blink     = (nattr & FTATTR_BLINK)     ? 1 : 0;
    underline = (nattr & FTATTR_UNDERLINE) ? 1 : 0;
    italic    = (nattr & FTATTR_ITALIC)    ? 1 : 0;
#ifdef FTCONF_ANSI_REVERSE
    reverse   = (nattr & FTATTR_REVERSE)   ? 1 : 0;
#endif

    ofg = FTATTR_GETFG(oattr);
    obg = FTATTR_GETBG(oattr);
    obold      = (oattr & FTATTR_BOLD)      ? 1 : 0;
    oblink     = (oattr & FTATTR_BLINK)     ? 1 : 0;
    ounderline = (oattr & FTATTR_UNDERLINE) ? 1 : 0;
    oitalic    = (oattr & FTATTR_ITALIC)    ? 1 : 0;
#ifdef FTCONF_ANSI_REVERSE
    oreverse   = (oattr & FTATTR_REVERSE)   ? 1 : 0;
#endif

    // we dont use "disable blink/bold" commands,
    // so if these settings are changed then we must reset.
    // another case is changing background to default background -
    // better use "RESET" to override it.
    // Same for foreground.
    if ((oblink     != blink     && !blink)     ||
        (obold      != bold      && !bold)      ||
        (ounderline != underline && !underline) ||
#ifdef FTCONF_ANSI_REVERSE
        (oreverse   != reverse   && !reverse)   ||
#endif
        (oitalic    != italic    && !italic)    ||
        (bg == FTATTR_DEFAULT_BG && obg != bg)  ||
        (fg == FTATTR_DEFAULT_FG && ofg != fg)  )
    {
        // lead must be 1 since this is the first check.
        if (lead) lead = 0; else *s++ = ';';
        *s++ = '0';

        ofg = FTATTR_DEFAULT_FG;
        obg = FTATTR_DEFAULT_BG;
        obold = oblink = ounderline = oitalic = 0;
#ifdef FTCONF_ANSI_REVERSE
        oreverse = 0;
#endif
    }

    if (bold && !obold)
    {
        if (lead) lead = 0; else *s++ = ';';
        *s++ = '1';

#ifdef FTCONF_WORKAROUND_BOLD
        // Issue here:
        // PacketSite does not understand ESC[1m. It needs ESC[1;37m
        // NetTerm defaults bold color to yellow.
        // As a result, we use ESC[1;37m for the case.
        if (fg == FTATTR_DEFAULT_FG)
            ofg = ~ofg;
#endif // FTCONF_WORKAROUND_BOLD
    }
    if (italic && !oitalic)
    {
        if (lead) lead = 0; else *s++ = ';';
        *s++ = '3';
    }
    if (underline && !ounderline)
    {
        if (lead) lead = 0; else *s++ = ';';
        *s++ = '4';
    }
    if (blink && !oblink)
    {
        if (lead) lead = 0; else *s++ = ';';
        *s++ = '5'; // XXX 5(slow) or 6(fast)?
    }
#ifdef FTCONF_ANSI_REVERSE
    if (reverse && !oreverse)
    {
        if (lead) lead = 0; else *s++ = ';';
        *s++ = '7';
    }
#endif
    if (ofg != fg)
    {
        if (lead) lead = 0; else *s++ = ';';
        *s++ = '3';
        *s++ = '0' + fg;
    }
    if (obg != bg)
    {
        if (lead) lead = 0; else *s++ = ';';
        *s++ = '4';
        *s++ = '0' + bg;
    }
    *s++ = 'm';
    *s++ = 0;
    return 1;
}

int
fterm_strdlen(const char *s)
{
    char ansi = 0;
    int sz = 0;

    // the logic should match outc().

    while (s && *s)
    {
        if (!ansi) // ansi == 0
        {
            switch(*s)
            {
                case ESC_CHR:
                    ansi++;
                    break;

                case '\r':
                case '\n':
                    break;

                case '\b':
                    if (sz) sz--;
                    break;

                case '\t':
                    // XXX how to deal with this?
                    sz ++;
                    break;

                default:
                    if (isascii((unsigned char)*s)) {
                        if (isprint((unsigned char)*s))
                            sz++;
                    } else if (MB_IS_BIG5) {
                        sz++;
                    } else {
                        sz += mb_width(s);
                        s += mb_bytes(s);
                        continue;
                    }
                    break;
            }
        }
        else if (ansi == 1)
        {
            if (*s == '[')
                ansi = 2;
            else if (*s == ']')
                ansi = 3;
            else
                ansi = 0;
        }
        else if (ansi == 2) // CSI
        {
            if (!ANSI_IS_PARAM(*s))
                ansi = 0;
        }
        else if (ansi == 3) // OSC
        {
            if (*s == '\x07')
                ansi = 0;
            else if (*s == ESC_CHR && *(s + 1) == '\\')
            {
                s++;
                ansi = 0;
            }
        }
        s++;
    }
    return sz;
}

void
fterm_rawattr(ftattr rattr)
{
    char cmd[FTATTR_MINCMD*2];
    if (!fterm_chattr(cmd, ft.rattr, rattr))
        return;

    fterm_raws(cmd);
    ft.rattr = rattr;
}

void
fterm_rawattr_half(ftattr rattr)
{
    char cmd[FTATTR_MINCMD*2];
    if (!fterm_chattr(cmd, ft.rattr, rattr))
        return;

    fterm_raws(ESC_STR "[66;");
    fterm_raws(cmd + 2);
    ft.rattr = rattr;
}

void
fterm_rawnum(int arg)
{
    if (arg < 0 || arg > 99)
    {
        // complex. use printf.
        fterm_raws(TEMPFORMAT(16, "%d", arg));
    } else if (arg < 10) {
        // 0 .. 10
        fterm_rawc('0' + arg);
    } else {
        fterm_rawc('0' + arg/10);
        fterm_rawc('0' + arg%10);
    }
}
void
fterm_rawcmd(int arg, int defval, char c)
{
    fterm_rawc(ESC_CHR);
    fterm_rawc('[');
    if (arg != defval)
        fterm_rawnum(arg);
    fterm_rawc(c);
}

void
fterm_rawcmd2(int arg1, int arg2, int defval, char c)
{
    fterm_rawc(ESC_CHR);
    fterm_rawc('[');

    // See FTCONF_ANSICMD2_OMIT
    // XXX Win/DOS telnet does now accept omitting first value
    // ESC[nX and ESC[n;X works, but ESC[;mX does not work.
    if (arg1 != defval || arg2 != defval)
    {
#if (FTCONF_ANSICMD2_OMIT >= 2)
        if (arg1 != defval)
#endif
            fterm_rawnum(arg1);

#if (FTCONF_ANSICMD2_OMIT >= 1)
        if (arg2 != defval)
#endif
        {
            fterm_rawc(';');
            fterm_rawnum(arg2);
        }
    }
    fterm_rawc(c);
}

void
fterm_rawclear(void)
{
    if (ft.rurl != 0)
        fterm_rawurl(0);
    fterm_rawhome();
    // ED: CSI n J, 0 = cursor to bottom, 2 = whole
    fterm_raws(ESC_STR "[2J");
}

void
fterm_rawclreol(void)
{
    if (ft.rurl != 0)
        fterm_rawurl(0);
#ifdef FTCONF_CLEAR_SETATTR
    // ftattr oattr = ft.rattr;
    // XXX If we skip with "backround only" here, future updating
    // may get wrong attributes. Or not? (consider DBCS...)
    // if (FTATTR_GETBG(oattr) != FTATTR_GETBG(FTATTR_ERASE))
    fterm_rawattr(FTATTR_ERASE);
#endif

    // EL: CSI n K, n = 0
    fterm_raws(ESC_STR "[K");

#ifdef FTCONF_CLEAR_SETATTR
    // No need to do so? because we will always reset attribute...
    // fterm_rawattr(oattr);
#endif
}

void
fterm_rawhome(void)
{
    if (ft.rurl != 0)
        fterm_rawurl(0);
    // CUP: CSI n ; m H
    fterm_raws(ESC_STR "[H");
    ft.rx = ft.ry = 0;
}

void
fterm_rawmove_rel(int dy, int dx)
{
#ifndef FTCONF_USE_ANSI_RELMOVE
    // Old BBS system does not output relative moves (ESC[ABCD) .
    // Poor terminals (ex, pcman-1.0.5-FF20.xpi)
    // do not support relmoves
    fterm_rawmove(ft.ry + dy, ft.rx + dx);
#else
    if (!dx)
    {
        int y = ranged(dy + ft.ry, 0, ft.rows-1);
        dy = y - ft.ry;
        if (!dy)
            return;

        fterm_rawcmd(abs(dy), 1, dy < 0 ? 'A' : 'B');
        ft.ry = y;
    }
    else if (!dy)
    {
        int x = ranged(dx + ft.rx, 0, ft.cols-1);
        dx = x - ft.rx;
        if (!dx)
            return;

        fterm_rawcmd(abs(dx), 1, dx < 0 ? 'D' : 'C');
        ft.rx = x;
    }
    else
    {
        // (dy, dx) are given - use fterm_move.
        fterm_rawmove(ft.ry + dy, ft.rx + dx);
    }
#endif
}

void
fterm_rawmove(int y, int x)
{
    y = ranged(y, 0, ft.rows-1);
    x = ranged(x, 0, ft.cols-1);

    if (y == ft.ry && x == ft.rx)
        return;

    if (ft.rurl != 0)
        fterm_rawurl(0);

    // CUP: CSI n ; m H
    fterm_rawcmd2(y+1, x+1, 1, 'H');

    ft.ry = y;
    ft.rx = x;
}

void
fterm_rawmove_opt(int y, int x)
{
    // optimized move
    int ady = abs(y-ft.ry), adx=abs(x-ft.rx);

    if (!adx && !ady)
        return;

    if (ft.rurl != 0)
        fterm_rawurl(0);

#ifdef DBG_DISABLE_OPTMOVE
    return fterm_rawmove(y, x);
#endif

    // known hacks: \r = (x=0), \b=(x--), \n = (y++)
    //
    // Warning: any optimization here should not change displayed content,
    // because we don't have information about content variation information
    // (eg, invalid DBCS bytes will become special marks) here.
    // Any hacks which will try to display data from FTCMAP should be done
    // inside dirty-map calculation, for ex, using spaces to move right,
    // or re-print content.

#ifndef DBG_TEXT_FD
    // x=0: the cheapest output. However not work for text mode fd output.
    // a special case is "if we have to move y to up".
    // and FTCONF_ANSICMD2_OMIT < 1 (cannot omit x).
#if FTCONF_ANSICMD2_OMIT < 1
    if (y >= ft.ry)
#endif
    if (adx && x == 0)
    {
        fterm_rawc('\r');
        ft.rx = x = adx = 0;
    }

#endif // !DBG_TEXT_FD

    // x--: compare with FTMV_COST: ESC[m;nH costs 5-8 bytes
    // in order to prevent wrap, don't use bs when rx exceed boundary (ft.cols)
    if (x < ft.rx && y >= ft.ry && (adx+ady) < FTMV_COST && ft.rx < ft.cols)
    {
        while (adx > 0)
            fterm_rawc('\b'), adx--;
        ft.rx = x;
    }

    // finishing movement
    if (y > ft.ry && ady < FTMV_COST && adx == 0)
    {
        while (ft.ry++ < y)
            fterm_rawc('\n');
        ft.ry = y;
    }
    else if (ady && adx)
    {
        fterm_rawmove(y, x);
    }
    else if (ady)
    {
        fterm_rawmove_rel(y-ft.ry, 0);
    }
    else if (adx)
    {
        fterm_rawmove_rel(0, x-ft.rx);
    }
}

void
fterm_rawcursor(void)
{
#ifdef _WIN32
    COORD cursor;
    cursor.X = ft.x;
    cursor.Y = ft.y;
    SetConsoleCursorPosition(hStdout, cursor);
#else
    if (ft.rurl != 0)
        fterm_rawurl(0);
    // fterm_rawattr(FTATTR_DEFAULT);
    fterm_rawattr(ft.attr);
    if (!FTCONF_AUTO_WRAP)
        fterm_rawmove_opt(ranged(ft.y, 0, ft.rows-1), ranged(ft.x, 0, ft.cols-1));
    else
        fterm_rawmove_opt(ft.y, ft.x);
#endif // !_WIN32
}

void
fterm_rawscroll (int dy)
{
    if (ft.rurl != 0)
        fterm_rawurl(0);
#ifdef FTCONF_USE_ANSI_SCROLL
    // SU: CSI n S (up)
    // SD: CSI n T (down)

    char cmd = (dy > 0) ? 'S' : 'T';
    int ady = abs(dy);
    if (ady == 0)
        return;
    if (ady >= ft.rows) ady = ft.rows;
    fterm_rawcmd(ady, 1, cmd);
    ft.scroll -= dy;

#else
    // VT100 flavor:
    //  *  ESC D: scroll down
    //  *  ESC M: scroll up
    //
    // Elder BBS systems works in a mixed way:
    // \n at (rows-1) as scroll()
    // and ESC-M at(0) as rscoll().
    //
    // SCP: CSI s / RCP: CSI u
    // Warning: cannot use SCP/RCP here, because on Win/DOS telnet
    // the position will change after scrolling (ex, (25,0)->(24,0).
    //
    // Since scroll does not happen very often, let's relax and not
    // optimize these commands here...

    int ady = abs(dy);
    if (ady == 0)
        return;
    if (ady >= ft.rows) ady = ft.rows;

    // we are not going to preserve (rx,ry)
    // so don't use fterm_move*.
    if (dy > 0)
    {
        fterm_rawcmd2(ft.rows, 1, 1, 'H');
    }
    else
    {
        fterm_rawcmd2(ft.rows + 1 - ady, 1, 1, 'H');
        fterm_raws(ESC_STR "[J");
        fterm_rawcmd2(1, 1, 1, 'H');
    }

    for (; ady > 0; ady--)
    {
        if (dy > 0)
        {
            // Win/DOS telnet may have extra text in new line,
            // because of the IME line.
#ifdef FTCONF_USE_VT100_SCROLL
            fterm_raws(ESC_STR "D" ESC_STR "[K"); // ESC_STR "[K");
#else
            fterm_raws("\n" ESC_STR "[K");
#endif
        } else {
            fterm_raws(ESC_STR "M"); // ESC_STR "[K");
        }
    }

    // Do not use optimized move here, because in poor terminals
    // the coordinates are already out of sync.
    fterm_rawcmd2(ft.ry+1, ft.rx+1, 1, 'H');
    ft.scroll -= dy;
#endif
}

void
fterm_rawbegin()
{
#if !defined(_WIN32) && !defined(_PFTERM_TEST_MAIN)
    obegin_frame();
#endif
}

void
fterm_rawend()
{
#ifdef _PFTERM_TEST_MAIN
    fflush(stdout);
#elif !defined(_WIN32)
    oend_frame();
#endif
}

void
fterm_raws(const char *s)
{
    while (*s)
        fterm_rawc(*s++);
}

void
fterm_rawnc(int c, int n)
{
    while (n-- > 0)
        fterm_rawc(c);
}


//////////////////////////////////////////////////////////////////////////
// standout / standend minimal support
//////////////////////////////////////////////////////////////////////////
void
standout(void)
{
    attrset(attrget() | FTATTR_STANDOUT);
}

void
standend(void)
{
    attrset(attrget() & ~FTATTR_STANDOUT);
}

//////////////////////////////////////////////////////////////////////////
// grayout advanced control
//////////////////////////////////////////////////////////////////////////

static void
grayout_apply_rect(int y, int end, int x_start, int x_end, ftattr enable_mask, ftattr disable_mask)
{
    int x;
    y = ranged(y, 0, ft.rows - 1);
    end = ranged(end, 0, ft.rows);
    x_start = ranged(x_start, 0, ft.cols);
    x_end = ranged(x_end, 0, ft.cols);
    for (; y < end; y++) {
        for (x = x_start; x < x_end; x++) {
            if (disable_mask)
                FTAMAP(y)[x] &= ~disable_mask;
            if (enable_mask)
                FTAMAP(y)[x] |= enable_mask;
        }
    }
}

static void
grayout_apply(int y, int end, ftattr enable_mask, ftattr disable_mask)
{
    grayout_apply_rect(y, end, 0, ft.cols, enable_mask, disable_mask);
}

void
grayout_rect(int y, int end, int x_start, int x_end, int level)
{
    fterm_markdirty();
    switch (level) {
        case GRAYOUT_LOCATOR:
            grayout_apply_rect(y, end, x_start, x_end, FTATTR_LOCATOR, 0);
            return;
        case GRAYOUT_LOCEND:
            grayout_apply_rect(y, end, x_start, x_end, 0, FTATTR_LOCATOR);
            return;
        case GRAYOUT_STANDOUT:
            grayout_apply_rect(y, end, x_start, x_end, FTATTR_STANDOUT, 0);
            return;
        case GRAYOUT_STANDEND:
            grayout_apply_rect(y, end, x_start, x_end, 0, FTATTR_STANDOUT);
            return;
    }
}

static void
grayout_shift(int y, int end, int right, ftattr attr1, ftattr attr2)
{
    int x;
    for (; y < end; y++) {
        for (x = 0; x < ft.cols - 1; x++) {
            if (right) {
                if (FTAMAP(y)[x] & attr1)
                    FTAMAP(y)[x] |= attr2;
                else
                    FTAMAP(y)[x] |= attr1;
            } else {
                if (FTAMAP(y)[x] & attr2)
                    FTAMAP(y)[x] &= ~attr2;
                else
                    FTAMAP(y)[x] &= ~attr1;
            }
        }
    }
}

void
grayout(int y, int end, int level)
{
    ftattr grattr = FTATTR_DEFAULT;

    y   = ranged(y,   0, ft.rows-1);
    end = ranged(end, 0, ft.rows-1);
    fterm_markdirty();

    // modify attribute based on existing data.
    switch (level) {
        case GRAYOUT_COLORBOLD:
            grayout_shift(y, end, 1, FTATTR_BOLD, FTATTR_BLINK);
            return;

        case GRAYOUT_COLORNORM:
            grayout_shift(y, end, 0, FTATTR_BOLD, FTATTR_BLINK);
            return;

        case GRAYOUT_LOCATOR:
            grayout_apply(y, end, FTATTR_LOCATOR, 0);
            return;

        case GRAYOUT_LOCEND:
            grayout_apply(y, end, 0, FTATTR_LOCATOR);
            return;

        case GRAYOUT_STANDOUT:
            grayout_apply(y, end, FTATTR_STANDOUT, 0);
            return;

        case GRAYOUT_STANDEND:
            grayout_apply(y, end, 0, FTATTR_STANDOUT);
            return;
    }

    // filling with current attributes.
    switch (level) {
        case GRAYOUT_BOLD:
            grattr |= FTATTR_BOLD;
            break;

        case GRAYOUT_DARK:
            grattr = FTATTR_MAKE(0,0);
            grattr |= FTATTR_BOLD;
            break;

        case GRAYOUT_NORM:
            // normal text
            break;
    }

    for (; y <= end; y++)
    {
        ftattr_fill(FTAMAP(y), grattr, ft.cols);
    }
}

//////////////////////////////////////////////////////////////////////////
// environment specific
//////////////////////////////////////////////////////////////////////////

#ifndef _PFTERM_TEST_MAIN

void TSA_NO_ANALYSIS
scr_dump(screen_backup_t *psb)
{
    int y = 0;
    char *p = NULL;

    psb->row= ft.rows;
    psb->col= ft.cols;
    psb->y   = ft.y;
    psb->x   = ft.x;
    p = psb->raw_memory =
        malloc (ft.rows * ft.cols * (sizeof(ftchar) + sizeof(ftattr) + sizeof(fturl_id)));

    for (y = 0; y < ft.rows; y++)
    {
        memcpy(p, FTCMAP(y), ft.cols * sizeof(ftchar));
        p += ft.cols * sizeof(ftchar);
        memcpy(p, FTAMAP(y), ft.cols * sizeof(ftattr));
        p += ft.cols * sizeof(ftattr);
        memcpy(p, FTUMAP(y), ft.cols * sizeof(fturl_id));
        p += ft.cols * sizeof(fturl_id);
    }
}

void TSA_NO_ANALYSIS
scr_restore(const screen_backup_t *psb)
{
    int y = 0;
    char *p = NULL;
    int c = ft.cols, r = ft.rows;
    if (!psb || !psb->raw_memory)
        return;

    p = psb->raw_memory;
    c = ranged(c, 0, psb->col);
    r = ranged(r, 0, psb->row);

    ft.y = ranged(psb->y, 0, ft.rows-1);
    ft.x = ranged(psb->x, 0, ft.cols-1);
    clrscr();

    for (y = 0; y < r; y++)
    {
        memcpy(FTCMAP(y), p, c * sizeof(ftchar));
        p += psb->col * sizeof(ftchar);
        memcpy(FTAMAP(y), p, c * sizeof(ftattr));
        p += psb->col * sizeof(ftattr);
        memcpy(FTUMAP(y), p, c * sizeof(fturl_id));
        p += psb->col * sizeof(fturl_id);
    }

    free(psb->raw_memory);
    ft.dirty = 1;
    refresh();
}


void
region_scroll_up(int top, int bottom)
{
    int i;
    uint16_t r0;

    // logic same with old screen.c
    if (top > bottom) {
        i = top;
        top = bottom;
        bottom = i;
    }
    if (top < 0 || bottom >= ft.rows)
        return;

    r0 = ft.rmap[ft.mi][top];

    for (i = top; i < bottom; i++)
    {
        ft.rmap[ft.mi][i] = ft.rmap[ft.mi][i+1];
    }
    ft.rmap[ft.mi][bottom] = r0;

    clrregion(bottom, bottom);
    fterm_markdirty();
}

#endif

//////////////////////////////////////////////////////////////////////////
// adapter
//////////////////////////////////////////////////////////////////////////

int
fterm_typeahead(void)
{
#ifdef _PFTERM_TEST_MAIN
    return 0;
#else
    return vkey_is_typeahead();
#endif
}

void
fterm_rawc(int c)
{
#ifdef _PFTERM_TEST_MAIN
    // if (c == ESC_CHR) putchar('*'); else
    putchar(c);
#else
    ochar(c);
#endif
}

void
fterm_rawnewline(void)
{
#ifdef _PFTERM_TEST_MAIN
    putchar('\n');
#else
    ochar('\r');
    ochar('\n');
#endif
}

void
fterm_rawflush(void)
{
#ifdef _PFTERM_TEST_MAIN
    fflush(stdout);
#else
    oflush();
#endif
}

//////////////////////////////////////////////////////////////////////////
// test
//////////////////////////////////////////////////////////////////////////

#ifdef _PFTERM_TEST_MAIN
int main(int argc, char* argv[])
{
    char buf[512];
    initscr();

    if (argc < 2)
    {
#if 0
        // DBCS test
        char *a1 = ANSI_COLOR(1;33) "測試" ANSI_COLOR(34) "中文"
            ANSI_REVERSE "測試" ANSI_RESET "測試"
            "測試a" ANSI_RESET "\n";
        outstr(a1);
        move(0, 2);
        outstr("中文1");
        outstr(ANSI_COLOR(1;33)"中文2");
        outstr(" 銝苒x85");
        outstr("okok herer\x8a");

        move(0, 8);
        inansistr(buf, sizeof(buf)-1);

        move(3,5); outs(ANSI_RESET "(From inansistr:) "); outs(buf);
        move(7, 3);
        sprintf(buf, "strlen()=%d\n", fterm_strdlen(a1));
        outstr(buf);
        refresh();
        getchar();

        outs(ANSI_COLOR(1;33) "test " ANSI_COLOR(34) "x"
                ANSI_RESET "te" ANSI_COLOR(43;0;1;35) " st"
                ANSI_RESET "testx\n");
        refresh();
        getchar();

        clear();
        outs("中文中文中文中文中文中文中文中文中文中文中文中文");
        move(0, 0);
        outs(" this\xFF (ff)is te.(80 tail)->\x80 (80)");
        refresh();
        getchar();
#endif

#if 1
        // test resize
        clear(); move(1, 0); outs("test resize\n");
        doupdate(); getchar();
        // expand X
        resizeterm(25,200);
        clear(); move(20, 0); clrtoeol(); outs("200x25");
        doupdate(); getchar();
        // resize back
        resizeterm(25,80);
        clear(); move(20, 0); clrtoeol(); outs("80x25");
        doupdate(); getchar();
        // expand Y
        resizeterm(60,80);
        clear(); move(20, 0); clrtoeol(); outs("80x60");
        doupdate(); getchar();
        // see if you crash here.
        resizeterm(60,200);
        clear(); move(20, 0); clrtoeol(); outs("200x60");
        doupdate(); getchar();
#endif

#if 0
        // test optimization
        clear();
        move(1, 0);
        outs("x++ optimization test\n");
        outs("1 2  3   4    5     6      7       8        9         0\n");
        outs("1122233334444455555566666667777777788888888899999999990\n");
        refresh();
        getchar();

        move(2, 0);
        outs("1122233334444455555566666667777777788888888899999999990\n");
        outs("1 2  3   4    5     6      7       8        9         0\n");
        refresh();
        getchar();

        rscroll();
        refresh();
        getchar();
#endif
    } else {
        FILE *fp = fopen(argv[1], "r");
        int c = 0;

        while (fp && (c=getc(fp)) > 0)
        {
            outc(c);
        }
        fclose(fp);
        refresh();
    }

    endwin();
    printf("\ncomplete. enter to exit.\n");
    getchar();
    return 0;
}
#endif // _PFTERM_TEST_MAIN

#endif // defined(USE_PFTERM)

// vim:ts=4:sw=4:expandtab
