#include "bbs.h"

#if !defined(USE_PFTERM)

#define o_clear()     output(clearbuf,clearbuflen)
#define o_cleol()     output(cleolbuf,cleolbuflen)
#define o_scrollrev() output(scrollrev,scrollrevlen)
#define o_standup()   output(strtstandout,strtstandoutlen)
#define o_standdown() output(endstandout,endstandoutlen)

static unsigned short cur_ln = 0, cur_col = 0;
static unsigned char docls;
static unsigned char standing = NA;
static int      scrollcnt, tc_col, tc_line;
static unsigned char _typeahead = 1;

#define MODIFIED (1)		/* if line has been modifed, screen output */
#define STANDOUT (2)		/* if this line has a standout region */

static
screenline_t* GetLine(int i) {
    return &big_picture[(i + roll) % t_lines];
}

static
screenline_t* GetCurrentLine() {
    return GetLine(cur_ln);
}

void
change_scroll_range(int top, int bottom)
{
    char            buf[16], *p;

    SNPRINTF(buf, ESC_STR "[%d;%dr", top + 1, bottom + 1);
    for (p = buf; *p; p++)
	ochar(*p);
}

void
scroll_forward(void)
{
    ochar(ESC_CHR);
    ochar('D');
}

void
do_move(int destcol, int destline)
{
    char            buf[16], *p;

    SNPRINTF(buf, ANSI_MOVETO(%d,%d), destline + 1, destcol + 1);
    for (p = buf; *p; p++)
	ochar(*p);
}

void
do_save_cursor(void)
{
    ochar(ESC_CHR);
    ochar('7');
}

void
do_restore_cursor(void)
{
    ochar(ESC_CHR);
    ochar('8');
}


void
initscr(void)
{
    if (!big_picture) {
	big_picture = (screenline_t *) calloc(t_lines, sizeof(screenline_t));
	docls = YEA;
    }
}

int
resizeterm(int rows, int cols GCC_UNUSED)
{
    screenline_t   *new_picture;
    int             i;

    if (rows == t_lines || !big_picture)
	return 0;

    new_picture = (screenline_t *) calloc(rows, sizeof(screenline_t));
    if (new_picture == NULL) {
	syslog(LOG_ERR, "calloc(): %m");
	return 0;
    }
    // Copy the lines in screen order, so roll starts over within rows.
    for (i = 0; i < rows && i < t_lines; i++)
	new_picture[i] = *GetLine(i);
    free(big_picture);
    big_picture = new_picture;
    roll = 0;
    return 1;
}

void
move(int y, int x)
{
    if (y < 0) y = 0;
    if (y >= t_lines) y = t_lines - 1;
    if (x < 0) x = 0;
    if (x >= ANSILINELEN) x = ANSILINELEN - 1;

    cur_ln = y;
    cur_col = 0;
    if (x > 0) {
	screenline_t *slp = GetLine(y);
	slp->data[slp->len] = 0;
	int r = stream_col_offset(x, (char *)slp->data, NULL);
	cur_col = (r >= 0) ? r : (slp->len - r);
	if (cur_col >= ANSILINELEN)
	    cur_col = ANSILINELEN - 1;
    }
}

void
getyx(int *py, int *px)
{
    int y = cur_ln, x = cur_col;
    if (y < 0) y = 0;
    if (y >= t_lines) y = t_lines - 1;
    if (x < 0) x = 0;
    if (x >= ANSILINELEN) x = ANSILINELEN - 1;

    *py = y;
    if (x == 0) {
	*px = 0;
	return;
    }

    screenline_t *slp = GetLine(y);
    if (x <= slp->len) {
	char c = slp->data[x];
	slp->data[x] = 0;
	*px = stream_width((char *)slp->data);
	slp->data[x] = c;
    } else {
	slp->data[slp->len] = 0;
	*px = stream_width((char *)slp->data) + (x - slp->len);
    }
}

static void
rel_move(int was_col, int was_ln, int new_col, int new_ln)
{
    if (new_ln >= t_lines || new_col >= t_columns)
	return;

    tc_col = new_col;
    tc_line = new_ln;
    if (new_col == 0) {
	if (new_ln == was_ln) {
	    if (was_col)
		ochar('\r');
	    return;
	} else if (new_ln == was_ln + 1) {
	    ochar('\n');
	    if (was_col)
		ochar('\r');
	    return;
	}
    }
    if (new_ln == was_ln) {
	if (was_col == new_col)
	    return;

	if (new_col == was_col - 1) {
	    ochar(Ctrl('H'));
	    return;
	}
    }
    do_move(new_col, new_ln);
}

static void
standoutput(const char *buf, int ds, int de, int sso, int eso)
{
    int             st_start, st_end;

    if (eso <= ds || sso >= de) {
	output(buf + ds, de - ds);
    } else {
	st_start = MAX(sso, ds);
	st_end = MIN(eso, de);
	if (sso > ds)
	    output(buf + ds, sso - ds);
	o_standup();
	output(buf + st_start, st_end - st_start);
	o_standdown();
	if (de > eso)
	    output(buf + eso, de - eso);
    }
}

void
redrawwin(void)
{
    register screenline_t *bp;
    register int    i, j;
    int len;

    o_clear();
    for (tc_col = tc_line = i = 0, j = roll; i < t_lines; i++, j++) {
	if (j >= t_lines)
	    j = 0;
	bp = &big_picture[j];
	if ((len = bp->len)) {
	    rel_move(tc_col, tc_line, 0, i);

	    if (!(bp->mode & STANDOUT) &&
		    (HasUserFlag(UF_DBCS_NOINTRESC)) &&
		    mbs_remove_intr_escape(bp->data, &len))
	    {
		// if anything changed, dirty whole line.
		bp->len = len;
	    }

	    if (bp->mode & STANDOUT) {
		standoutput((char *)bp->data, 0, len, bp->sso, bp->eso);
	    }
	    else
		output((char *)bp->data, len);
	    tc_col += len;
	    if (tc_col >= t_columns) {
		if (automargins)
		    tc_col = t_columns - 1;
		else {
		    tc_col -= t_columns;
		    tc_line++;
		    if (tc_line >= t_lines)
			tc_line = b_lines;
		}
	    }
	    bp->mode &= ~(MODIFIED);
	    bp->oldlen = len;
	}
    }
    {
	int y, x;
	getyx(&y, &x);
	rel_move(tc_col, tc_line, x, y);
    }
    docls = scrollcnt = 0;
    oflush();
}

int
typeahead(int fd)
{
    switch(fd)
    {
	case TYPEAHEAD_NONE:
	    _typeahead = 0;
	    break;
	case TYPEAHEAD_STDIN:
	    _typeahead = 1;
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
    if (_typeahead && vkey_is_typeahead())
	return;
    doupdate();
}

void
doupdate(void)
{
    /* TODO remove unnecessary refresh() call, to save CPU time */
    register screenline_t *bp = big_picture;
    register int    i, j;
    int len;
    if ((docls) || (abs(scrollcnt) >= (t_lines - 3))) {
	redrawwin();
	return;
    }
    if (scrollcnt < 0) {
	if (!scrollrevlen) {
	    redrawwin();
	    return;
	}
	rel_move(tc_col, tc_line, 0, 0);
	do {
	    o_scrollrev();
	} while (++scrollcnt);
    } else if (scrollcnt > 0) {
	rel_move(tc_col, tc_line, 0, b_lines);
	do {
	    ochar('\n');
	} while (--scrollcnt);
    }
    for (i = 0, j = roll; i < t_lines; i++, j++) {
	if (j >= t_lines)
	    j = 0;
	bp = &big_picture[j];
	len = bp->len;

	if (bp->mode & MODIFIED && bp->smod < len)
	{
	    bp->mode &= ~(MODIFIED);

	    if (!(bp->mode & STANDOUT) &&
		(HasUserFlag(UF_DBCS_NOINTRESC)) &&
		mbs_remove_intr_escape(bp->data, &len))
	    {
		// if anything changed, dirty whole line.
		bp->len = len;
		bp->smod = 0; bp->emod = len;
	    }

// disable this if you encounter some bugs.
// bug history:
// (1) input number (goto) in bbs list (search_num) [solved: search_num merged to vget]
// (2) some empty lines becomes weird (eg, b_config) [not seen anymore?]
	    if (bp->smod > 0 && memchr(bp->data, ESC_CHR, bp->smod)) {
		bp->smod = 0;
		bp->emod = len - 1;
	    }

	    if (bp->emod >= len)
		bp->emod = len - 1;
	    rel_move(tc_col, tc_line, bp->smod, i);

	    if (bp->mode & STANDOUT)
		standoutput((char *)bp->data, bp->smod, bp->emod + 1,
			    bp->sso, bp->eso);
	    else
		output((char *)&bp->data[bp->smod], bp->emod - bp->smod + 1);
	    tc_col = bp->emod + 1;
	    if (tc_col >= t_columns) {
		if (automargins)
		    tc_col = t_columns - 1;
		else {
		    tc_col -= t_columns;
		    tc_line++;
		    if (tc_line >= t_lines)
			tc_line = b_lines;
		}
	    }
	}
	if (bp->oldlen > len) {
	    /* XXX len/oldlen also count the length of escape sequence,
	     * before we fix it, we must print ANSI_CLRTOEND everywhere */
	    rel_move(tc_col, tc_line, len, i);
	    o_cleol();
	}
	bp->oldlen = len;
    }

    {
	int y, x;
	getyx(&y, &x);
	rel_move(tc_col, tc_line, x, y);
    }

    oflush();
}

void
clear(void)
{
    register screenline_t *slp;

    register int    i;

    docls = YEA;
    cur_col = cur_ln = roll = 0;
    for(i=0; i<t_lines; i++) {
	slp = &big_picture[i];
	slp->mode = slp->len = slp->oldlen = 0;
    }
}

void
clrtoeol(void)
{
    register screenline_t *slp = GetCurrentLine();

    standing = NA;

    if (cur_col <= slp->sso)
	slp->mode &= ~STANDOUT;

    /*
    if (cur_col == 0) // TODO and contains ANSI
    {
	// workaround poor ANSI issue
	size_t sz = (slp->len > slp->oldlen) ? slp->len : slp->oldlen;
	sz = (sz < ANSILINELEN) ? sz : ANSILINELEN;
	memset(slp->data, ' ', sz);
	slp->len = 0;
	return;
    }
    */

    if (cur_col > slp->len)
	memset(&slp->data[slp->len], ' ', cur_col - slp->len + 1);
    else if (cur_col < slp->len)
	memset(&slp->data[cur_col], ' ', slp->len - cur_col + 1);
    slp->len = cur_col;
}


void newwin	(int nlines, int ncols, int y, int x)
{
    int i=0, oy, ox;
    getyx(&oy, &ox);

    while (nlines-- > 0)
    {
	move(y++, x);
	for (i = 0; i < ncols; i++)
	    outc(' ');
    }
    move(oy, ox);
}

/**
 * 從目前的行數(scr_ln) clear 到第 line 行
 */
void
clrtoln(int line)
{
    register screenline_t *slp;
    register int    i, j;

    for (i = cur_ln, j = i + roll; i < line; i++, j++) {
	if (j >= t_lines)
	    j -= t_lines;
	slp = &big_picture[j];
	slp->mode = slp->len = 0;
	if (slp->oldlen)
	    slp->oldlen = SCR_COLS;
    }
}

/**
 * 從目前的行數(scr_ln) clear 到底
 */
inline void
clrtobot(void)
{
    clrtoln(t_lines);
}

void
outc(unsigned char c)
{
    register screenline_t *slp = GetCurrentLine();
    register int    i;

    // 0xFF is invalid for most cases (even DBCS),
    if (c == 0xFF || c == 0x00)
	return;

    if (c == '\t') {
	int x, y;

	getyx(&y, &x);

	i = 8 - (x & 7);

	for (;i > 0; i--)
	    outc(' ');

	return;
    }

    if (c == '\n' || c == '\r') {
	if (standing) {
	    slp->eso = MAX(slp->eso, cur_col);
	    standing = NA;
	}
	if ((i = cur_col - slp->len) > 0)
	    memset(&slp->data[slp->len], ' ', i + 1);
	slp->len = cur_col;
	cur_col = 0;
	if (cur_ln < t_lines)
	    cur_ln++;
	return;
    }

    // Keep slp->len <= ANSILINELEN so data[len] stays in bounds.
    if (cur_col >= ANSILINELEN)
	return;

    if (cur_col >= slp->len) {
	if (cur_col > slp->len)
	    memset(&slp->data[slp->len], ' ', cur_col - slp->len);
	slp->data[cur_col] = '\0';
	slp->len = cur_col + 1;
    }

    // Force dirty when writing or overwriting ESC_CHR so escape sequences
    // at the same offset are never partially emitted.
    if (slp->data[cur_col] != c || c == ESC_CHR || slp->data[cur_col] == ESC_CHR) {
	slp->data[cur_col] = c;
	if (!(slp->mode & MODIFIED))
	    slp->smod = slp->emod = cur_col;
	slp->mode |= MODIFIED;
	if (cur_col > slp->emod)
	    slp->emod = cur_col;
	if (cur_col < slp->smod)
	    slp->smod = cur_col;
#ifdef USE_ESC_HACK
        // TODO If anything before cur_col has ESCAPE or if c is the second byte
        // of a DBCS, re-invalidate whole line.
        for (i = 0; i < cur_col; i++) {
            if (slp->data[i] != ESC_CHR)
                continue;
            slp->smod = 0;
        }
#endif
    }

    cur_col++;
}

void
outs(const char *str)
{
    if (!str)
	return;
    while (*str) {
	outc(*str++);
    }
}

void
outns(const char *str, int n)
{
    if (!str)
	return;
    while (*str && n-- > 0) {
	outc(*str++);
    }
}

void
outstr(const char *str)
{
    // XXX TODO cannot prepare DBCS-ready environment?

    outs(str);
}

void
start_url(const char *url)
{
    (void)url;
}

void
end_url(void)
{
}

const char *
get_url_at(int y, int x)
{
    (void)y;
    (void)x;
    return NULL;
}

void
set_url_enabled(bool enabled)
{
    (void)enabled;
}

void
addch(unsigned char c)
{
    outc(c);
}

void
addstr(const char *s)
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
    outs(s);
}


void
scroll(void)
{
    scrollcnt++;
    if (++roll >= t_lines)
	roll = 0;
    move(b_lines, 0);
    clrtoeol();
}

void
rscroll(void)
{
    scrollcnt--;
    if (--roll < 0)
	roll = b_lines;
    move(0, 0);
    clrtoeol();
}

void
region_scroll_up(int top, int bottom)
{
    int             i;

    if (top > bottom) {
	i = top;
	top = bottom;
	bottom = i;
    }
    if (top < 0 || bottom >= t_lines)
	return;

    for (i = top; i < bottom; i++)
	big_picture[i] = big_picture[i + 1];
    memset(big_picture + i, 0, sizeof(*big_picture));
    memset(big_picture[i].data, ' ', SCR_COLS);
    do_save_cursor();
    change_scroll_range(top, bottom);
    do_move(0, bottom);
    scroll_forward();
    change_scroll_range(0, t_lines - 1);
    do_restore_cursor();
    refresh();
}

// readback
int
instr(char *str)
{
    register screenline_t *slp = GetCurrentLine();
    *str = 0;
    if (!slp)
	return 0;
    slp->data[slp->len] = 0;
    return strip_control_sequence(str, (char*)slp->data);
}

int
innstr(char *str, int n)
{
    register screenline_t *slp = GetCurrentLine();
    char buf[ANSILINELEN];
    *str = 0;
    if (!slp || n <= 0)
	return 0;
    slp->data[slp->len] = 0;
    int len = strip_control_sequence(buf, (char*)slp->data);
    strlcpy(str, buf, n);
    return len < n ? len : n - 1;
}

int
inansistr(char *str, int n)
{
    register screenline_t *slp = GetCurrentLine();
    *str = 0;
    if (!slp || n <= 0)
	return 0;
    slp->data[slp->len] = 0;
    size_t len = strlcpy(str, (char*)slp->data, n);
    return (int)len < n ? (int)len : n - 1;
}

// level:
// -1 - bold out
//  0 - dark text
//  1 - text
//  2 - no highlight (not implemented)
void
grayout(int y, int end, int level)
{
    register screenline_t *slp = NULL;
    char buf[ANSILINELEN];
    int i = 0;

    // Attribute toggles; pfterm keeps them per cell.
    switch (level) {
	case GRAYOUT_LOCATOR:
	case GRAYOUT_LOCEND:
	case GRAYOUT_STANDOUT:
	case GRAYOUT_STANDEND:
	    grayout_rect(y, end, 0, t_columns, level);
	    return;
    }

    if (y < 0) y = 0;
    if (end > b_lines) end = b_lines;

    // TODO change to y <= end someday
    // loop lines
    for (; y <= end; y ++)
    {
	// modify by scroll
	i = y + roll;
	if (i < 0)
	    i += t_lines;
	else if (i >= t_lines)
	    i %= t_lines;

	slp = &big_picture[i];

	if (slp->len < 1)
	    continue;

	if (slp->len >= ANSILINELEN)
	    slp->len = ANSILINELEN -1;

	// tweak slp
	slp->data[slp->len] = 0;
	slp->mode &= ~STANDOUT;
	slp->mode |= MODIFIED;
	slp->oldlen = 0;
	slp->sso = slp->eso = 0;
	slp->smod = 0;

	// make slp->data a pure string
	for (i=0; i<slp->len; i++)
	{
	    if (!slp->data[i])
		slp->data[i] = ' ';
	}

	slp->len = strip_control_sequence(buf, (char*)slp->data);

	switch(level)
	{
	    case GRAYOUT_DARK: // dark text
	    case GRAYOUT_BOLD:// bold text
	    {
		const char *prefix = level < 0 ? ANSI_COLOR(1) : ANSI_COLOR(1;30;40);
		// Cut the text, not the escapes, and don't split a character.
		int maxlen = sizeof(slp->data) - 1 - strlen(prefix) -
			     strlen(ANSI_RESET ANSI_CLRTOEND);
		if (slp->len > maxlen) {
		    buf[maxlen] = 0;
		    mbs_safe_trim(buf);
		    slp->len = strlen(buf);
		}
		int n = snprintf((char*)slp->data, sizeof(slp->data),
			"%s%.*s" ANSI_RESET ANSI_CLRTOEND,
			prefix, slp->len, buf);
		// snprintf returns the untruncated length.
		slp->len = MIN(n, (int)sizeof(slp->data) - 1);
	    }
		break;

	    case GRAYOUT_NORM: // Plain text
		memcpy(slp->data, buf, slp->len + 1);
		break;
	}
	slp->emod = slp->len -1;
    }
}

// Simplified: a line here has one standout region and no per-column
// attributes, so the locator and standout levels set or clear that region
// over columns [x_start, x_end) of lines [y, end). Other levels are ignored.
void
grayout_rect(int y, int end, int x_start, int x_end, int level)
{
    bool on;

    switch (level) {
	case GRAYOUT_LOCATOR:
	case GRAYOUT_STANDOUT:
	    on = true;
	    break;
	case GRAYOUT_LOCEND:
	case GRAYOUT_STANDEND:
	    on = false;
	    break;
	default:
	    return;
    }

    if (y < 0) y = 0;
    if (end > t_lines) end = t_lines;
    for (; y < end; y++) {
	screenline_t *slp = GetLine(y);

	if (slp->len < 1)
	    continue;
	if (on) {
	    const char *s = (const char *)slp->data;
	    int i, esc = -1;

	    slp->data[slp->len] = 0;
	    slp->sso = stream_col_offset(x_start, s, NULL);
	    slp->eso = stream_col_offset(x_end, s, NULL);
	    // End before escapes at x_end, so they still color the text after.
	    for (i = slp->sso; i < slp->eso; ) {
		if (s[i] == ESC_CHR) {
		    if (esc < 0)
			esc = i;
		    i = skip_control_sequence(s + i) - s;
		} else {
		    esc = -1;
		    i++;
		}
	    }
	    if (esc >= 0)
		slp->eso = esc;
	    slp->mode |= STANDOUT;
	} else {
	    slp->mode &= ~STANDOUT;
	}
	slp->mode |= MODIFIED;
	slp->smod = 0;
	slp->emod = slp->len - 1;
    }
}

static size_t screen_backupsize(int len, const screenline_t *bp)
{
    int i;
    size_t sum = 0;
    for(i = 0; i < len; i++)
	sum += ((char*)&bp[i].data - (char*)&bp[i]) + bp[i].len;
    return sum;
}

// XXX TODO FIXME
// scrolling is not well-supported ...

void TSA_NO_ANALYSIS scr_dump(screen_backup_t *old)
{
    int i;
    size_t offset = 0;
    void *buf;
    screenline_t* bp = big_picture;

    buf = old->raw_memory = malloc(screen_backupsize(t_lines, big_picture));

    old->col = t_columns;
    old->row = t_lines;
    old->roll = roll;
    getyx(&old->y, &old->x);

    for(i = 0; i < t_lines; i++) {
	/* backup header */
	memcpy((char*)buf + offset, &bp[i], ((char*)&bp[i].data - (char*)&bp[i]));
	offset += ((char*)&bp[i].data - (char*)&bp[i]);

	/* backup body */
	memcpy((char*)buf + offset, &bp[i].data, bp[i].len);
	offset += bp[i].len;
    }
}

void TSA_NO_ANALYSIS scr_restore(const screen_backup_t *old)
{
    int i;
    size_t offset=0;
    void *buf = old->raw_memory;
    screenline_t* bp = big_picture;
    const int len = MIN(old->row, t_lines);

    // XXX simple step to solve scrolling issue...
    roll = (old->roll < t_lines) ? old->roll : 0;

    for(i = 0; i < len; i++) {
	/* restore header */
	memcpy(&bp[i], (char*)buf + offset, ((char*)&bp[i].data - (char*)&bp[i]));
	offset += ((char*)&bp[i].data - (char*)&bp[i]);

	/* restore body */
	memcpy(&bp[i].data, (char*)buf + offset, bp[i].len);
	offset += bp[i].len;
    }

    free(old->raw_memory);
    move(old->y, old->x);
    redrawwin();
}

#endif //  !defined(USE_PFTERM)

// vim:sw=4
