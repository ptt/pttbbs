#include "bbs.h"
#include "vtkbd.h"

/*
 * vtuikit.c (was: visio.c)
 * piaip's new implementation of virtual terminal user interface toolkits
 *
 * This is not the original visio.c from Maple3.
 * We just borrowed its file name and few API names/prototypes
 * then re-implemented everything from scratch :)
 *
 * We will try to keep the API behavior similiar (to help porting)
 * but won't stick to it.
 * Maybe at the end only 'vmsg' and 'vmsgf' will still be compatible....
 *
 * m3 visio = (ptt) vtuikit+vtkbd+screen/term.
 *
 * Author: Hung-Te Lin (piaip), April 2008.
 *
 * Copyright (c) 2008-2009 Hung-Te Lin <piaip@csie.ntu.edu.tw>
 * Distributed under BSD license (GPL compatible).
 *
 * Redistribution and use in source and binary forms, with or without
 * modification, are permitted provided that the following conditions are met:
 *
 *   * Redistributions of source code must retain the above copyright
 *     notice, this list of conditions and the following disclaimer.
 *   * Redistributions in binary form must reproduce the above copyright
 *     notice, this list of conditions and the following disclaimer in the
 *     documentation and/or other materials provided with the distribution.
 *
 * To add API here, please...
 * (1) name the API in prefix of 'v'.
 * (2) use only screen.c APIs.
 * (3) take care of wide screen and DBCS.
 * (4) utilize the colos in vtuikit.h, and name asa VCLR_* (vtuikit color)
 */

// ---- DEFINITION ---------------------------------------------------
#define VBUFLEN		(ANSILINELEN)

// ---- UTILITIES ----------------------------------------------------
static void
outnc(int n, unsigned char c)
{
    while (n-- > 0)
	outc(c);
}

void
nblank(int n)
{
    outnc(n, ' ');
}

static void
fillns(int n, const char *s)
{
    int cols = 0;
    int d = stream_col_offset(n, s, &cols);
    outns(s, d);
    if (n > cols)
        nblank(n - cols);
}

// ---- VREF API --------------------------------------------------

/**
 * vscr_save(): 傳回目前畫面的備份物件。
 */
/* vscr_save() and vscr_restore() hand the backup over in the handle, which
 * the analysis can't follow. */
VREFSCR TSA_NO_ANALYSIS
vscr_save(void)
{
    // TODO optimize memory allocation someday.
    screen_backup_t *o = (screen_backup_t*)malloc(sizeof(screen_backup_t));
    assert(o);
    scr_dump(o);
    return o;
}

/**
 * vscr_restore(obj): 使用並刪除畫面的備份物件。
 */
void TSA_NO_ANALYSIS
vscr_restore(VREFSCR obj)
{
    screen_backup_t *o = (screen_backup_t*)obj;
    if (o)
    {
	scr_restore(o);
	memset(o, 0, sizeof(screen_backup_t));
	free(o);
    }
}

/**
 * vcur_save(): 傳回目前游標的備份物件。
 */
VREFCUR
vcur_save(void)
{
    // XXX 偷懶不 new object 了， pointer 夠大
    int y, x;
    VREFCUR v;
    getyx(&y, &x);
    v = ((unsigned short)y << 16) | (unsigned short)x;
    return v;
}

/**
 * vcur_restore(obj): 使用並刪除游標的備份物件。
 */
void
vcur_restore(VREFCUR o)
{
    int y, x;
    y = (unsigned int)(o);
    x = (unsigned short)(y & 0xFFFF);
    y = (unsigned short)(y >> 16);
    move(y, x);
}

// ---- LOW LEVEL API -----------------------------------------------

/**
 * prints(fmt, ...): 使用 outs/outc 輸出並格式化字串。
 */
void
prints(const char *fmt,...)
{
    va_list args;
    char buff[VBUFLEN];

    va_start(args, fmt);
    vsnprintf(buff, sizeof(buff), fmt, args);
    va_end(args);

    outs(buff);
}

/**
 * mvprints(int y, int x, fmt, ...): 使用 mvouts 輸出並格式化字串。
 */
void
mvprints(int y, int x, const char *fmt, ...)
{
    va_list args;
    char buff[VBUFLEN];

    va_start(args, fmt);
    vsnprintf(buff, sizeof(buff), fmt, args);
    va_end(args);

    mvouts(y, x, buff);
}

/**
 * mvouts(y, x, str): = mvaddstr
 */
void
mvouts(int y, int x, const char *str)
{
    move(y, x);
    clrtoeol();
    outs(str);
}

void
outs_vbuf(VBUF *v)
{
    int c;
    while (EOF != (c = vbuf_pop(v)))
	outc(c);
}

void
outns_vbuf(VBUF *v, int n)
{
    int c;
    while (EOF != (c = vbuf_pop(v)) && n-- > 0)
	outc(c);
}

/**
 * vfill(n, flags, s): 印出並填滿 n 個字元的空間
 *
 * @param n	space to occupy
 * @param flags	VFILL_* parameters
 * @param s	string to display
 */
void
vfill(int n, int flags, const char *s)
{
    // warning: flag determination must take care of default values.
    char has_ansi = ((flags & VFILL_HAS_ANSI) || (*s == ESC_CHR));
    char has_border = !(flags & VFILL_NO_BORDER);

    if (n < 1)
	return;

    // quick return
    if (!*s)
    {
	nblank(n);
	return;
    }

    // calculate border size (always draw because n > 0)
    if (has_border)
	n--;

    if (n > 0)
    {
	if (flags & VFILL_RIGHT_ALIGN)
	{
	    // right-align
	    int l = stream_width(s);

	    if (l >= n) // '=' prevents blanks
		l = n;
	    else {
		nblank(n - l);
		n = l;
	    }
	    // leave the task to left-align
	}

	// left-align
	fillns(n, s);
    }

    // print border if required
    if (has_border)
	outc(' ');

    // close fill.
    if (has_ansi)
	outs(ANSI_RESET);
}

/**
 * vpad(n, pattern): 填滿 n 個字元 (使用的格式為 pattern)
 *
 * @param n 要填滿的字元數 (無法填滿時會使用空白填補)
 * @param pattern 填充用的字串
 */
inline void
vpad(int n, const char *pattern)
{
    int len = stream_width(pattern);
    // assert(len > 0);

    while (n >= len)
    {
	outs(pattern);
	n -= len;
    }
    if (n) nblank(n);
}

/**
 * vgety(): 取得目前所在位置的行數
 *
 * 考慮到 ANSI 系統，getyx() 較為少用且危險。
 * vgety() 安全而明確。
 */
inline int
vgety(void)
{
    int y, x;
    getyx(&y, &x);
    return y;
}

/**
 * vgetx(): 取得目前所在位置的欄位
 */
inline int
vgetx(void)
{
    int y, x;
    getyx(&y, &x);
    return x;
}

// ---- HIGH LEVEL API -----------------------------------------------

/**
 * vshowmsg(s): 在底部印出指定訊息或單純的暫停訊息
 *
 * @param s 指定訊息。 NULL: 任意鍵繼續。 s: 若有 \t 則後面字串靠右 (若無則顯示任意鍵)
 */
void
vshowmsg(const char *msg)
{
    int w = SAFE_MAX_COL;
    move(b_lines, 0); clrtoeol();

    if (!msg)
    {
	// print default message in middle
	outs(VCLR_PAUSE_PAD);
	outc(' '); // initial one space

	w -= stream_width(VMSG_PAUSE);
	w--; // initial space
	vpad(w/2, VMSG_PAUSE_PAD);
	outs(VCLR_PAUSE);
	outs(VMSG_PAUSE);
	outs(VCLR_PAUSE_PAD);
	vpad(SAFE_MAX_COL - vgetx(), VMSG_PAUSE_PAD);
    } else {
	// print in left, with floating (if \t exists)
	const char *pfloat = strchr(msg, '\t');

	outs(VCLR_MSG VMSG_MSG_PREFIX);
	if (pfloat) {
	    outns(msg, pfloat - msg);
	    pfloat++;
	} else {
	    outs(msg);
	    pfloat = VMSG_MSG_FLOAT;
	}

	int rem = SAFE_MAX_COL - vgetx();
	int szfloat = stream_width(pfloat);
	if (rem >= szfloat) {
	    nblank(rem - szfloat);
	    outs(VCLR_MSG_FLOAT);
	    outs(pfloat);
	} else if (rem > 0) {
	    nblank(rem);
	}
    }

    // safe blank
    outs(" " ANSI_RESET);
}

/**
 * vans(s): 在底部印出訊息與小輸入欄，並傳回使用者的輸入(轉為小寫)。
 *
 * @param s 指定訊息，見 vshowmsg
 */
int
vans(const char *msg)
{
    char buf[3];

    move(b_lines, 0);
    clrtoeol();
    outs(msg);
    vgets(buf, sizeof(buf), VGET_LOWERCASE);
    return (unsigned char)buf[0];
}

/**
 * vansf(s, ...): 在底部印出訊息與小輸入欄，並傳回使用者的輸入(轉為小寫)。
 *
 * @param s 指定訊息，見 vshowmsg
 */

/**
 * vmsg(s): 在底部印出指定訊息或單純的暫停訊息，並傳回使用者的按鍵。
 *
 * @param s 指定訊息，見 vshowmsg
 */
int
vmsg(const char *msg)
{
    int i = 0;

    vshowmsg(msg);

    // wait for key
    i = vkey_any();

    // clear message bar
    move(b_lines, 0);
    clrtoeol();

    return i;
}


/**
 * vmsgf(s, ...): 格式化輸出暫停訊息並呼叫 vmsg)。
 *
 * @param s 格式化的訊息
 */
int
vmsgf(const char *fmt,...)
{
    char   msg[VBUFLEN];
    va_list ap;
    va_start(ap, fmt);
    vsnprintf(msg, sizeof(msg), fmt, ap);
    va_end(ap);

    return vmsg(msg);
}

int
verror(int err, const char *msg)
{
    return vmsgf("系統錯誤: %s%s",
		 (err == ENOSPC || err == EDQUOT) ? "磁碟空間已滿，" : "",
		 msg);
}

/**
 * vbarlr(s): 從現在位置開始印出 s 後畫滿螢幕 (MAX_COL)
 *
 * @param s 靠左對齊的字串 (可含 ANSI 碼)
 */
void
vbar(const char *s)
{
    vbarlr(s, NULL);
}

/**
 * vbarlr(l, r): 從現在位置開始左右對齊畫滿螢幕 (MAX_COL)
 *
 * @param l 靠左對齊的字串 (可含 ANSI 碼)
 * @param r 靠右對齊的字串 (可含 ANSI 碼，後面不會補空白)
 */
void
vbarlr(const char *l, const char *r)
{
    int szr = stream_width(r);

    clrtoeol();
    outs(l);
    int rem = MAX_COL - vgetx();

    if (rem > szr)
    {
	nblank(rem - szr);
	rem = szr;
    }

    if (rem == szr && szr > 0)
	outs(r);
    else if (rem > 0)
	nblank(rem);

    outs(ANSI_RESET);
}

void
vs_rectangle_simple(int l, int t, int r, int b)
{
    int ol = l;

    assert( l + 4 <= r &&
	    t + 2 <= b);

    // draw top line
    move(t++, ol); l = ol+2;
    outs("┌");
    while (l < r-2) { outs("─"); l+= 2; }
    outs("┐");
    if (l+2 < r) outs(" ");

    while (t < b)
    {
	move(t++, ol); l = ol+2;
	outs("│");
	// while (l < r-2) { outs("  "); l+= 2; }
	l += (r-l-1)/2*2;
	move(t-1, l);
	outs("│");
	if (l+2 < r) outs(" ");
    }

    // draw bottom line
    move(t++, ol); l = ol+2;
    outs("└");
    while (l < r-2) { outs("─"); l+= 2; }
    outs("┘");
    if (l+2 < r) outs(" ");
}

// ---- THEMED FORMATTING OUTPUT -------------------------------------

/**
 * vs_header(title, mid, right): 清空螢幕並輸出完整標題 (填滿MAX_COL)
 *
 * 適合主選單、主要列表式瀏覽畫面 (看板列表、文章列表、使用者列表等需顯示全域脈絡的功能)
 *
 * @param title: 靠左的主要標題，不會被切斷。
 * @param mid: 置中說明，可被切齊。
 * @param right: 靠右的說明，空間夠才會顯示。
 * @param mid_cb: 若非 NULL，繪製 mid 時會呼叫 mid_cb(x_start, x_end) 通知座標範圍。
 */
void
vs_draw_header(const char *title, const char *mid, const char *right,
          void (*mid_cb)(int x_start, int x_end))
{
    int w = MAX_COL;
    int szmid   = mid   ? stream_width(mid) : 0;
    int szright = right ? stream_width(right) : 0;

    cmd_bar_clear_row_hotspots(0);

    move(0, 0);
    clrtoeol();
    outs(VCLR_HEADER);

    if (title)
    {
	outs(VMSG_HEADER_PREFIX);
	outs(title);
	outs(VMSG_HEADER_POSTFIX);
	w -= vgetx();
    }

    // determine if we need to truncate or center mid,
    // and if we can display right message.
    if (szmid >= w)
	szmid = w;
    else {
	int l = (MAX_COL-szmid)/2;
	l -= (MAX_COL-w);
	if (l > 0)
	    nblank(l), w -= l;
    }

    if (szmid + szright > w)
	szright = 0;

    if (szmid) {
	if (mid_cb)
	    mid_cb(MAX_COL - w, MAX_COL - w + szmid);
	if (*mid != ESC_CHR)
	    outs(VCLR_HEADER_MID);
	fillns(szmid, mid);
	outs(VCLR_HEADER);
    }
    nblank(w - szmid - szright);

    if (szright) {
	if (*right != ESC_CHR)
	    outs(VCLR_HEADER_RIGHT);
	outs(right);
    }
    outs(ANSI_RESET "\n");
}

void
vs_header(const char *title, const char *mid, const char *right,
          void (*mid_cb)(int x_start, int x_end))
{
    clear();
    cmd_bar_clear_hotspots();
    vs_draw_header(title, mid, right, mid_cb);
}

/**
 * vs_hdr(title): 清空螢幕並輸出簡易的標題 (不填滿)
 *
 * 適合單一主題的填表、設定或簡短問答功能 (如給錢、寄信、查詢網友等)
 *
 * @param title
 */
void
vs_hdr(const char *title)
{
    clear();
    outs(VCLR_HDR VMSG_HDR_PREFIX);
    outs(title);
    outs(VMSG_HDR_POSTFIX ANSI_RESET "\n");
}

/**
 * vs_hdr2(left, right): 清空螢幕並輸出簡易左右兩段式的標題(填滿)
 *
 * 適合「主分類 + 副標題/目標/長說明」或標題會隨狀態動態改變的複合式功能
 * (如聊天室、系統通知、子系統工具)。
 *
 * @param left: 靠左的主要標題，不會被切斷。
 * @param right: 靠右的說明，空間夠才會顯示。
 */
void
vs_hdr2(const char *left, const char *right)
{
    clear();
    vs_draw_hdr2(left, right);
}

/**
 * vs_draw_hdr2(left, right): 不清空螢幕，在頂端輸出簡易左右兩段式的標題
 *
 * @param left:  靠左的主要標題，不會被切斷。
 * @param right: 文字靠左，用完剩下的所有空間
 */
void
vs_draw_hdr2(const char *left, const char *right)
{
    move(0, 0);
    outs(VCLR_HDR2_LEFT " ");
    outs(left);
    outs(" " VCLR_HDR2_RIGHT " ");

    int w = MAX_COL - vgetx();
    if (w > 0)
	fillns(w, right);

    outs(ANSI_RESET "\n");
}

int
vs_row_line(int row_bit)
{
    switch (row_bit) {
        case VS_HEADER:     return 0;
        case VS_SUB_HEADER: return 1;
        case VS_COL_HEADER: return 2;
        case VS_DATA:       return 3;
        case VS_SUB_FOOTER: return b_lines - 1;
        case VS_FOOTER:     return b_lines;
        default:            return -1;
    }
}

static int curr_locator_y = -1;
static int curr_hs_y = -1;
static int curr_hs_x1 = -1;
static int curr_hs_x2 = -1;
static int locator_top = -1;
static int locator_bottom = -1;
static int last_hover_y = -1;
static int last_hover_x = -1;

static void
vs_locator_clear_hs(void)
{
    if (curr_hs_y >= 0 && curr_hs_y < t_lines && curr_hs_x2 > curr_hs_x1) {
        grayout_rect(curr_hs_y, curr_hs_y + 1, curr_hs_x1, curr_hs_x2, GRAYOUT_LOCEND);
    }
    curr_hs_y = -1;
    curr_hs_x1 = -1;
    curr_hs_x2 = -1;
}

static void
vs_locator_clear_row(void)
{
    if (curr_locator_y >= 0 && curr_locator_y < t_lines) {
        grayout(curr_locator_y, curr_locator_y + 1, GRAYOUT_LOCEND);
    }
    curr_locator_y = -1;
}

void
vs_locator_clear(void)
{
    vs_locator_clear_row();
    vs_locator_clear_hs();
}

void
vs_locator_set(int y)
{
    vs_locator_clear_hs();
    if (curr_locator_y == y)
        return;
    vs_locator_clear_row();
    if (y >= 0 && y < t_lines) {
        grayout(y, y + 1, GRAYOUT_LOCATOR);
        curr_locator_y = y;
    }
}

static void
vs_locator_set_hs(int y, int x1, int x2)
{
    vs_locator_clear_row();
    if (curr_hs_y == y && curr_hs_x1 == x1 && curr_hs_x2 == x2)
        return;
    vs_locator_clear_hs();
    if (y >= 0 && y < t_lines && x2 > x1) {
        grayout_rect(y, y + 1, x1, x2, GRAYOUT_LOCATOR);
        curr_hs_y = y;
        curr_hs_x1 = x1;
        curr_hs_x2 = x2;
    }
}

void
vs_locator_set_bounds(int top, int bottom)
{
    locator_top = top;
    locator_bottom = bottom;
    if (last_hover_y >= 0) {
        int hx1, hx2;
        if (cmd_bar_get_hotspot_rect(last_hover_y, last_hover_x, &hx1, &hx2)) {
            vs_locator_set_hs(last_hover_y, hx1, hx2);
            return;
        }
        if (locator_top >= 0 && last_hover_y >= top && last_hover_y < bottom) {
            vs_locator_set(last_hover_y);
            return;
        }
    }
    vs_locator_clear();
}

int
vs_locator_handle_motion(int y, int x)
{
    last_hover_y = y;
    last_hover_x = x;
    int hx1, hx2;
    if (cmd_bar_get_hotspot_rect(y, x, &hx1, &hx2)) {
        int prev_y = curr_hs_y, prev_x1 = curr_hs_x1, prev_x2 = curr_hs_x2;
        int prev_row = curr_locator_y;
        vs_locator_set_hs(y, hx1, hx2);
        if (prev_row >= 0 || prev_y != y || prev_x1 != hx1 || prev_x2 != hx2)
            refresh();
        return 1;
    }
    if (locator_top >= 0 && y >= locator_top && y < locator_bottom) {
        int prev_row = curr_locator_y;
        int prev_hs = curr_hs_y;
        vs_locator_set(y);
        if (prev_hs >= 0 || prev_row != y)
            refresh();
        return 1;
    }
    if (curr_locator_y >= 0 || curr_hs_y >= 0) {
        vs_locator_clear();
        refresh();
    }
    return 1;
}

void
vs_locator_on_wheel(int y GCC_UNUSED, int x GCC_UNUSED)
{
    last_hover_y = -1;
    last_hover_x = -1;
    vs_locator_clear();
}

void
vs_locator_reset_hover(void)
{
    last_hover_y = -1;
    last_hover_x = -1;
    vs_locator_clear();
}

int
vs_footer_caption_width(const char *caption)
{
    if (!caption || !*caption)
	return 0;

    const char *text = caption;
    if (*text == ESC_CHR)
    {
	while (*text && *text != 'm')
	    text++;
	if (*text == 'm')
	    text++;
    }
    while (*text == ' ')
	text++;
    int tlen = strlen(text);
    while (tlen > 0 && text[tlen - 1] == ' ')
	tlen--;
    if (tlen <= 0)
	return 0;

    char buf[128];
    if (tlen >= (int)sizeof(buf))
	tlen = sizeof(buf) - 1;
    memcpy(buf, text, tlen);
    buf[tlen] = '\0';
    return stream_width(buf) + 2;
}

void
vs_footer_draw_caption(const char *caption)
{
    if (!caption || !*caption)
	return;
    const char *text = caption;
    if (*text == ESC_CHR)
    {
	while (*text && *text != 'm')
	    outc(*text++);
	if (*text == 'm')
	    outc(*text++);
    }
    else
    {
	outs(VCLR_FOOTER_CAPTION);
    }
    while (*text == ' ')
	text++;
    int tlen = strlen(text);
    while (tlen > 0 && text[tlen - 1] == ' ')
	tlen--;
    if (tlen > 0)
    {
	outc(' ');
	outns(text, tlen);
	outc(' ');
    }
}

/**
 * vs_footer(caption, msg): 在螢幕底部印出格式化的 caption msg (不可含 ANSI 碼)
 *
 * @param caption 左邊的分類字串
 * @param msg 訊息字串, \t 後文字靠右、最後面會自動留一個空白。
 */

void
vs_footer(const char *caption, const char *msg)
{
    int i = 0;

    if (caption && *caption)
    {
	move(b_lines, 0); clrtoeol();
	vs_footer_draw_caption(caption);
	i = vgetx();
    }
    else
    {
	if (vgety() != b_lines)
	    move(b_lines, 0);
	i = vgetx();
	clrtoeol();
    }

    if (!msg) msg = "";
    outs(VCLR_FOOTER);

    while (*msg && i < SAFE_MAX_COL)
    {
	if (*msg == '(')
	{
	    outs(VCLR_FOOTER_QUOTE);
	}
	else if (*msg == '\t')
	{
	    // if we don't have enough space, ignore whole.
	    int l = stream_width(++msg);
	    if (i + l > SAFE_MAX_COL) break;
	    l = SAFE_MAX_COL - l - i;
	    nblank(l);
	    i += l;
	    continue;
	}
	int w = mb_width(msg);
	int b = mb_bytes(msg);
	if (i + w > SAFE_MAX_COL)
	    break;
	outns(msg, b);
	i += w;
	if (*msg == ')')
	    outs(VCLR_FOOTER);
	msg += b;
    }
    nblank(SAFE_MAX_COL-i);
    outc(' ');
    outs(ANSI_RESET);
}

int
vs_cols_layout_ex(const VCOL *cols, VCOLW *ws, int n, int total_width, int expand_mode)
{
    if (!cols || !ws || n <= 0)
        return 0;

    memset(ws, 0, sizeof(VCOLW) * n);

    if (total_width <= 0)
        total_width = t_columns > 0 ? t_columns : 80;

    int min_w[64];
    int max_w[64];
    int order[64];

    if (n > 64)
        n = 64;

    for (int i = 0; i < n; i++) {
        min_w[i] = cols[i].minw > 0 ? cols[i].minw : 0;
        if (cols[i].maxw <= 0 || cols[i].maxw < min_w[i])
            max_w[i] = total_width;
        else
            max_w[i] = cols[i].maxw;
        order[i] = i;
    }

    // Sort order by priority descending (stable sort)
    for (int i = 0; i < n - 1; i++) {
        for (int j = 0; j < n - 1 - i; j++) {
            if (cols[order[j]].pri < cols[order[j + 1]].pri) {
                int tmp = order[j];
                order[j] = order[j + 1];
                order[j + 1] = tmp;
            }
        }
    }

    // Phase 1: Allocate min_width by priority
    int rem_w = total_width;
    for (int k = 0; k < n; k++) {
        int i = order[k];
        if (rem_w >= min_w[i]) {
            ws[i] = min_w[i];
            rem_w -= min_w[i];
        } else {
            ws[i] = 0;
        }
    }

    // Phase 2: Distribute remaining width proportionally or round-robin up to max_width
    if (expand_mode == VCOL_EXPAND_ROUND_ROBIN) {
        while (rem_w > 0) {
            VCOLPRI pri1 = -32768;
            bool found = false;
            for (int i = 0; i < n; i++) {
                if ((ws[i] > 0 || min_w[i] == 0) && ws[i] < max_w[i]) {
                    if (!found || cols[i].pri > pri1) {
                        pri1 = cols[i].pri;
                        found = true;
                    }
                }
            }
            if (!found)
                break;

            int added = 0;
            for (int i = 0; i < n && rem_w > 0; i++) {
                if ((ws[i] > 0 || min_w[i] == 0) && ws[i] < max_w[i] && cols[i].pri == pri1) {
                    ws[i]++;
                    rem_w--;
                    added++;
                }
            }
            if (added == 0)
                break;
        }
    } else {
        while (rem_w > 0) {
            int total_weight = 0;
            for (int i = 0; i < n; i++) {
                if (ws[i] > 0 || (min_w[i] == 0 && rem_w > 0)) {
                    if (ws[i] < max_w[i]) {
                        int p = cols[i].pri;
                        total_weight += (p > 0) ? p : 1;
                    }
                }
            }

            if (total_weight <= 0)
                break;

            int added = 0;
            for (int i = 0; i < n && rem_w > 0; i++) {
                if (ws[i] < max_w[i] && (ws[i] > 0 || min_w[i] == 0)) {
                    int p = cols[i].pri;
                    int weight = (p > 0) ? p : 1;
                    int cap = max_w[i] - ws[i];
                    int share = (rem_w * weight) / total_weight;
                    if (share > cap)
                        share = cap;
                    if (share > 0) {
                        ws[i] += share;
                        rem_w -= share;
                        added += share;
                    }
                }
            }

            if (added == 0) {
                for (int k = 0; k < n && rem_w > 0; k++) {
                    int i = order[k];
                    if (ws[i] < max_w[i] && (ws[i] > 0 || min_w[i] == 0)) {
                        ws[i]++;
                        rem_w--;
                        added++;
                    }
                }
                if (added == 0)
                    break;
            }
        }
    }

    return total_width - rem_w;
}

static void
vs_col_render(const VCOL *col, int w, const char *s)
{
    if (w <= 0)
        return;

    if (!s)
        s = "";

    int right_align = (col) ? col->flags.right_align : 0;
    if (col && col->attr)
        outs(col->attr);

    int sw = stream_width(s);

    if (sw <= w) {
        if (right_align) {
            if (w > sw)
                nblank(w - sw);
            outs(s);
        } else {
            outs(s);
            if (w > sw)
                nblank(w - sw);
        }
    } else {
        if (w >= 2) {
            int real_cols = 0;
            int byte_len = stream_col_offset(w - 2, s, &real_cols);
            outns(s, byte_len);
            outs(VCOL_ELLIPSIS);
            if (w > real_cols + 2)
                nblank(w - (real_cols + 2));
        } else if (w == 1) {
            int real_cols = 0;
            int byte_len = stream_col_offset(1, s, &real_cols);
            if (byte_len > 0)
                outns(s, byte_len);
            else
                outc(' ');
        }
    }

    if (col && col->attr)
        outs(ANSI_RESET);
    else if (strchr(s, ESC_CHR))
        outs(ANSI_RESET);
}

void
vs_cols_array(const VCOL *cols, const VCOLW *ws, int n, const char *const *data, int num_data)
{
    if (!ws || n <= 0)
        return;

    for (int i = 0; i < n; i++) {
        const char *s = (data && i < num_data) ? data[i] : (cols && cols[i].label ? cols[i].label : "");
        vs_col_render(cols ? &cols[i] : NULL, ws[i], s);
    }
}

void
vs_cols_v(const VCOL *cols, const VCOLW *ws, int n, va_list ap)
{
    if (!ws || n <= 0)
        return;

    for (int i = 0; i < n; i++) {
        const char *s = va_arg(ap, const char *);
        vs_col_render(cols ? &cols[i] : NULL, ws[i], s);
    }
}

void
vs_cols(const VCOL *cols, const VCOLW *ws, int n, ...)
{
    va_list ap;
    va_start(ap, n);
    vs_cols_v(cols, ws, n, ap);
    va_end(ap);
}

/*
 * vs_multi_T_table_simple: render multiple T-type tables
 *
 * @param t_tables  NOTE: the pointers inside will be changed.
 *
 * T table format:
 * const char *table[] = {
 *   "caption", NULL,
 *   "lvar",   "rvar",
 *   NULL
 * };
 */
void
vs_multi_T_table_simple(
	const char * const **t_tables,   int  n_t_tables,
	const int  *col_widths,   const int  *l_widths,
	const char *attr_caption, const char *attr_l, const char *attr_r)
{
    int i;
    int incomplete;

    do
    {
	incomplete = n_t_tables;
	for (i = 0; i < n_t_tables; i++)
	{
	    const char *lvar = NULL, *rvar = "";

	    if (*t_tables[i])
	    {
		lvar = *t_tables[i]++;
		rvar = *t_tables[i]++;
	    }

	    if (!rvar) {
		// draw caption
		if (attr_caption) outs(attr_caption);
		vfill(col_widths[i], 0, lvar);
		continue;
	    }

	    if (!lvar) {
		// table is complete...
		incomplete --;
		lvar = "";
	    }

	    // draw table body
	    if(attr_l) outs(attr_l);
	    vfill(l_widths[i], 0, lvar);
	    if(attr_r) outs(attr_r);
	    vfill(col_widths[i] - l_widths[i], 0, rvar);
	}
	outc('\n');
    }
    while (incomplete);
}

// pmore_QuickRawModePref style pref setter, renders
// - title                             -
// - entry: options (separated by TAB) -
// - prompt                            -
int
vs_quick_pref(int default_value, const char *title, const char *entry,
              const char *options, const char *prompt) {
    int ystart = b_lines -2;
    int cOptions = 0;
    int index = default_value, k;
    const char *opt;

#ifdef HAVE_GRAYOUT
    grayout(0, ystart-1, GRAYOUT_DARK);
#endif // HAVE_GRAYOUT

    // adjust params
    if (!title)
        title = VMSG_QPREF_TITLE;
    if (!entry)
        entry = VMSG_QPREF_ENTRY;
    if (!prompt)
        prompt = VMSG_QPREF_PROMPT;
    assert(options && *options);

    while (1)
    {
        move(ystart, 0);
        clrtobot();
        outs(VCLR_QPREF_TITLE);
        vbar(title);
        move(ystart + 1, 0);
        outs(VCLR_QPREF_PROMPT);
        outs(entry);
        cOptions = 0;

        // list options
        opt = options;
        while (*opt) {
            const char *ptab = strchr(opt, '\t');
            int slen = ptab ? (ptab - opt) : (int)strlen(opt);
            outs(VCLR_QPREF_ENTRY_KEY);
            prints("%d", cOptions + 1);
            if (cOptions == index) {
                outs(VCLR_QPREF_ENTRY_ACTIVE);
                outc('*');
            } else {
                outs(VCLR_QPREF_ENTRY_TEXT);
                outc(' ');
            }
            outns(opt, slen);
            outs(ANSI_RESET);
            outc(' ');
            opt += slen;
            cOptions++;
            if (*opt)
                opt++;
        }

        k = vmsg(prompt);
        if (isascii(k) && isdigit(k)) {
            k = k - '1';
            if (k >= 0 && k < cOptions) {
                index = k;
                break;
            }
        } else if (k == KEY_LEFT) {
            if (index > 0) {
                index--;
                continue;
            }
        } else if (k == KEY_RIGHT) {
            if (index + 1 < cOptions) {
                index++;
                continue;
            }
        } else {
            break;
        }
    }
    return index;
}

////////////////////////////////////////////////////////////////////////
// DBCS Aware Helpers
////////////////////////////////////////////////////////////////////////

#define CHKDBCSTRAIL(_buf,_i) (ISDBCSAWARE() && mbs_status(_buf, _i) == MB_TRAILING)

////////////////////////////////////////////////////////////////////////
// History Helpers
////////////////////////////////////////////////////////////////////////
//
#define IH_BUFSIZE	(508)	    // smart packed buffer (total struct = 512B)
#define IH_MIN_SIZE	(2)	    // only keep string >= 2 bytes

typedef struct {
    uint16_t len;	    // total bytes currently stored in pool
    uint16_t curr;	    // byte offset of current recall entry in pool
    char pool[IH_BUFSIZE];  // packed null-terminated strings: "s0\0s1\0..."
} InputHistory;

static InputHistory ih; // everything initialized to zero.

int
InputHistoryExists(const char *s)
{
    uint16_t off = 0;

    if (!s || !*s)
	return 0;

    while (off < ih.len) {
	const char *ent = &ih.pool[off];
	if (strcmp(s, ent) == 0)
	    return off + 1;
	off += strlen(ent) + 1;
    }

    return 0;
}

int
InputHistoryAdd(const char *s)
{
    size_t l;
    int pos;

    if (!s)
	return 0;

    l = strlen(s);
    if (l < IH_MIN_SIZE || l >= IH_BUFSIZE)
	return 0;

    pos = InputHistoryExists(s);
    if (pos > 0) // found: remove old entry to move it to the end
    {
	uint16_t off = (uint16_t)(pos - 1);
	size_t ent_sz = strlen(&ih.pool[off]) + 1;
	assert(off + ent_sz <= ih.len);
	memmove(&ih.pool[off], &ih.pool[off + ent_sz], ih.len - (off + ent_sz));
	ih.len -= ent_sz;
    }

    // Evict oldest entries from front until there is enough space
    while (ih.len > 0 && ih.len + l + 1 > IH_BUFSIZE) {
	size_t first_sz = strlen(ih.pool) + 1;
	if (first_sz >= ih.len) {
	    ih.len = 0;
	    break;
	}
	memmove(ih.pool, &ih.pool[first_sz], ih.len - first_sz);
	ih.len -= first_sz;
    }

    // Append new entry at the end
    memcpy(&ih.pool[ih.len], s, l);
    ih.pool[ih.len + l] = '\0';
    ih.len += l + 1;
    ih.curr = ih.len;

    return 1;
}

static void
InputHistoryDelta(char *s, int sz, int d)
{
    if (ih.len == 0 || sz <= 0)
	return;

    if (d < 0) {
	uint16_t p = (ih.curr == 0 || ih.curr > ih.len) ? ih.len : ih.curr;
	p--;
	while (p > 0 && ih.pool[p - 1] != '\0')
	    p--;
	ih.curr = p;
    } else if (d > 0) {
	if (ih.curr >= ih.len) {
	    ih.curr = 0;
	} else {
	    ih.curr += strlen(&ih.pool[ih.curr]) + 1;
	    if (ih.curr >= ih.len)
		ih.curr = 0;
	}
    }

    // copy buffer
    strlcpy(s, &ih.pool[ih.curr], sz);
    mbs_safe_trim(s);
}

void
InputHistoryPrev(char *s, int sz)
{
    InputHistoryDelta(s, sz, -1);
}

void
InputHistoryNext(char *s, int sz)
{
    InputHistoryDelta(s, sz, +1);
}

////////////////////////////////////////////////////////////////////////
// vget*: mini editbox
////////////////////////////////////////////////////////////////////////

static int
_vgetcbhandler(VGET_FCALLBACK cbptr, int *pabort, int c, VGET_RUNTIME *prt, void *instance)
{
    if (!cbptr)
	return 0;

    switch(cbptr(c, prt, instance))
    {
	case VGETCB_NONE:
	    assert( prt->icurr >= 0 && prt->icurr <= prt->iend && prt->iend <= prt->len );
	    return 0;

	case VGETCB_NEXT:
	    assert( prt->icurr >= 0 && prt->icurr <= prt->iend && prt->iend <= prt->len );
	    return 1;

	case VGETCB_END:
	    assert( prt->icurr >= 0 && prt->icurr <= prt->iend && prt->iend <= prt->len );
	    *pabort = 1;
	    return 1;

	case VGETCB_ABORT:
	    assert( prt->icurr >= 0 && prt->icurr <= prt->iend && prt->iend <= prt->len );
	    *pabort = 1;
	    prt->icurr = 0;
	    prt->iend = 0;
	    prt->buf[0] = 0;
	    return 1;
    }
    assert(0); // shall never reach here
    return 0;
}

int
vgetstring_sz(char *_buf, size_t bufsz, int len, int flags, const char *defstr, const VGET_CALLBACKS *pcbs, void *instance)
{
    // rt.iend points to NUL address, and
    // rt.icurr points to cursor.
    int line, col;
    int abort = 0, dirty = 0;
    int c = 0;
    char ismsgline = 0;

    // callback
    VGET_CALLBACKS cb = {NULL};

    // always use internal buffer to prevent temporary input issue.
    char buf[SZ_COLS(STRLEN)] = "";  // zero whole.

    // it is wrong to design input with larger buffer
    // than STRLEN. Although we support large screen,
    // inputting huge line will just make troubles...
    if (len > STRLEN) len = STRLEN;
    assert(len >= 2);

    int max_col = len - 1;
    int max_bytes = MB_IS_UTF8 ? (max_col * 3 + 1) : len;
    if (max_bytes > (int)sizeof(buf))
	max_bytes = (int)sizeof(buf);
    if (bufsz != (size_t)-1 && bufsz > 0) {
	if (max_bytes > (int)bufsz)
	    max_bytes = (int)bufsz;
    } else {
	max_bytes = len;
    }

    // runtime structure
    VGET_RUNTIME    rt = { buf, max_bytes };


    // memset(buf, 0, len);
    if (defstr && *defstr)
    {
	strlcpy(buf, defstr, max_bytes);
	strip_control_sequence(buf, buf); // safer...
	mbs_safe_trim(buf);
	while ((int)stream_width(buf) > max_col && strlen(buf) > 0) {
	    buf[strlen(buf) - 1] = 0;
	    mbs_safe_trim(buf);
	}
	rt.icurr = rt.iend = strlen(buf);
    }

    // setup callbacks
    if (pcbs)
	cb = *pcbs;

    getyx(&line, &col);	    // now (line,col) is the beginning of our new fields.

    // XXX be compatible with traditional...
    if (line == b_lines - msg_occupied)
	ismsgline = 1;

    if (ismsgline)
	msg_occupied ++;

    // main loop
    while (!abort)
    {
	if (dirty)
	{
	    dirty = 0;
	    // callback: change
	    if (_vgetcbhandler(cb.change, &abort, c, &rt, instance))
		continue;
	}

	if (!(flags & VGET_NOECHO))
	{
	    // callback: redraw
	    if (_vgetcbhandler(cb.redraw, &abort, c, &rt, instance))
		continue;

	    // print current buffer
	    move(line, col);
	    clrtoeol();

	    if (!(flags & VGET_TRANSPARENT))
		outs(VCLR_INPUT_FIELD); // change color to prompt fields

            if (flags & VGET_PASSWORD) {
                int i;
                for (i = 0; i < rt.iend; i++)  {
                    outc('*');
                }
                for (; i < len; i++) {
                    outc(' ');
                }
            } else {
                vfill(len, 0, buf);
            }

	    if (!(flags & VGET_TRANSPARENT))
		outs(ANSI_RESET);

	    // move to cursor position
	    int cur_col = 0;
	    for (int p = 0; p < rt.icurr; p += mb_bytes(buf + p))
		cur_col += mb_width(buf + p);
	    move(line, col + cur_col);
	} else {
	    // to simulate the "clrtoeol" behavior...
	    // XXX make this call only once? or not?
	    clrtoeol();
	}
	c = (flags & VGET_EV_CHATMSG) ? vkey_ex(VKEY_EV_CHATMSG) : vkey();

	// callback: peek
	if (_vgetcbhandler(cb.peek, &abort, c, &rt, instance))
	    continue;

	// standard key bindings
	// note: if you processed anything, you must use 'continue' instead of 'break'.

	if (flags & VGET_NO_NAV_EDIT) {
	    // skip navigation editing keys
	} else switch (c) {

	    // standard navigation
	    case KEY_HOME:  case Ctrl('A'):
		rt.icurr = 0;
		continue;

	    case KEY_END:   case Ctrl('E'):
		rt.icurr = rt.iend;
		continue;

	    case KEY_LEFT:  case Ctrl('B'):
		if (rt.icurr > 0) {
		    rt.icurr--;
		    while (rt.icurr > 0 && CHKDBCSTRAIL(buf, rt.icurr))
			rt.icurr--;
		} else
		    bell();
		continue;

	    case KEY_RIGHT: case Ctrl('F'):
		if (rt.icurr < rt.iend) {
		    rt.icurr++;
		    while (rt.icurr < rt.iend && CHKDBCSTRAIL(buf, rt.icurr))
			rt.icurr++;
		} else
		    bell();
		continue;

	    // editing keys
	    case KEY_DEL:   case Ctrl('D'):
		if (rt.icurr < rt.iend) {
		    int n = 1;
		    while (rt.icurr + n < rt.iend && CHKDBCSTRAIL(buf, rt.icurr + n))
			n++;
		    memmove(buf + rt.icurr, buf + rt.icurr + n, rt.iend - rt.icurr - n + 1);
		    rt.iend -= n;
		    dirty = 1;
		}
		continue;

	    case Ctrl('Y'):
		rt.icurr = 0;
		// reuse Ctrl-K code
	    case Ctrl('K'):
		rt.iend = rt.icurr;
		if (!buf[rt.iend])
		    continue;
		buf[rt.iend] = 0;
		dirty = 1;
		continue;
	}

	switch (c) {
	    // history navigation
	    case KEY_DOWN: case Ctrl('N'):
		c = KEY_DOWN;
		// let UP do the magic.
	    case KEY_UP:   case Ctrl('P'):
		if (flags & (VGET_NOECHO | VGET_PASSWORD | VGET_DIGITS))
		    continue;
		if (!InputHistoryExists(buf))
		    InputHistoryAdd(buf);

		if (c == KEY_DOWN)
		    InputHistoryNext(buf, max_bytes);
		else
		    InputHistoryPrev(buf, max_bytes);
		while ((int)stream_width(buf) > max_col && strlen(buf) > 0) {
		    buf[strlen(buf) - 1] = 0;
		    mbs_safe_trim(buf);
		}
		rt.icurr = rt.iend = strlen(buf);
		dirty = 1;
		continue;
	}

	// the basic keys
	switch(c)
	{
	    // exiting keys
	    case KEY_ENTER:
		abort = 1;
		continue;

	    case Ctrl('C'):
		rt.icurr = rt.iend = 0;
		buf[0] = 0;
		buf[1] = c; // XXX this is a dirty hack...
		abort = 1;
		continue;

	    // standard editing keys: backspace
	    case KEY_BS:
		if (rt.icurr > 0) {
		    int prev = rt.icurr - 1;
		    while (prev > 0 && CHKDBCSTRAIL(buf, prev))
			prev--;
		    int n = rt.icurr - prev;
		    memmove(buf + prev, buf + rt.icurr, rt.iend - rt.icurr + 1);
		    rt.icurr = prev;
		    rt.iend -= n;
		    dirty = 1;
		} else
		    bell();
		continue;
	}

	// all special keys were processed, now treat as 'input data'.

	// content filter
	if (!vkey_isprint(c))
	{
	    bell(); continue;
	}
	if ((flags & VGET_DIGITS) &&
		( !isascii(c) || !isdigit(c)))
	{
	    bell(); continue;
	}
	if (flags & VGET_LOWERCASE)
	{
	    if (!isascii(c))
	    {
		bell(); continue;
	    }
	    c = tolower(c);
	}
	if  (flags & VGET_ASCII_ONLY)
	{
	    if (!isascii(c) || !isprint(c))
	    {
		bell(); continue;
	    }
	}

	char mb[5];
	int mblen = mb_from_vkey(c, mb);
	if (mblen <= 0 || rt.iend + mblen >= max_bytes)
	{
	    bell(); continue;
	}

	// enforce display width limit
	int add_width = mb_width(mb);
	if (max_bytes - rt.iend < mblen + 1 ||
	    (int)stream_width(buf) + add_width > max_col) {
	    bell();
	    continue;
	}

	// callback: data
	if (_vgetcbhandler(cb.data, &abort, c, &rt, instance))
	    continue;

	// size check again, due to data callback.
	if (rt.iend + mblen >= max_bytes)
	{
	    bell(); continue;
	}

	// add character bytes.
	memmove(buf + rt.icurr + mblen, buf + rt.icurr, rt.iend - rt.icurr + 1);
	memcpy(buf + rt.icurr, mb, mblen);
	rt.icurr += mblen;
	rt.iend += mblen;
	dirty = 1;
    }

    assert(rt.iend >= 0 && rt.iend < max_bytes);
    buf[rt.iend] = 0;

    mbs_safe_trim(buf);
    while ((int)stream_width(buf) > max_col && strlen(buf) > 0) {
	buf[strlen(buf) - 1] = 0;
	mbs_safe_trim(buf);
    }
    rt.iend = strlen(buf);

    // final filtering
    if (rt.iend && (flags & VGET_LOWERCASE))
	buf[0] = tolower(buf[0]);

    // save the history except password mode
    if (buf[0] && !(flags & (VGET_NOECHO | VGET_PASSWORD)))
	InputHistoryAdd(buf);

    // copy buffer!
    strlcpy(_buf, buf, max_bytes);
    if (rt.iend == 0 && max_bytes >= 2)
	_buf[1] = buf[1];

    // XXX update screen display
    if (ismsgline)
	msg_occupied --;

    /* because some code then outs so change new line.*/
    move(line+1, 0);

    return rt.iend;
}

int
vgets_sz(char *buf, size_t bufsz, int len, int flags)
{
    return vgetstr_sz(buf, bufsz, len, flags, "");
}

int
vgetstr_sz(char *buf, size_t bufsz, int len, int flags, const char *defstr)
{
    return vgetstring_sz(buf, bufsz, len, flags, defstr, NULL, NULL);
}

int
(vgets)(char *buf, int len, int flags)
{
    return vgetstr_sz(buf, (size_t)-1, len, flags, "");
}

int
(vgetstr)(char *buf, int len, int flags, const char *defstr)
{
    return vgetstring_sz(buf, (size_t)-1, len, flags, defstr, NULL, NULL);
}

int
(vgetstring)(char *_buf, int len, int flags, const char *defstr, const VGET_CALLBACKS *pcbs, void *instance)
{
    return vgetstring_sz(_buf, (size_t)-1, len, flags, defstr, pcbs, instance);
}

// -----------------------------------------------------------------------------
// vtextarea: a small text area, for comments and the like
//
// Like a text box on a phone: the text is kept as paragraphs (split by Enter)
// and wrapped to line_len columns as it is typed; each wrapped row becomes
// one output line. All rows fit on the screen (at most max_rows), so there
// is no scrolling or paging. The caller places it (opts y, x; by default it
// pops up from the bottom). It grows as rows are added and never shrinks,
// which would have to redraw what is under it.
//
// Rows are drawn like ruled paper, width + 1 columns each: the text in
// reverse, the room left as dim '_'. A soft wrapped row is reverse to its
// end, a row ended by Enter has one reverse cell (the line break) after its
// text, and the last row of the text a plain blank (an empty text, a
// reverse one).
// -----------------------------------------------------------------------------

#define VTA_MIN_ROWS    (2)
#define VCLR_TEXTAREA_BLANK ANSI_COLOR(0;1;30)    // the room left in a row

static const cmd_t multiline_cmds[] = {
    { Ctrl('X'),    "送出", "送出內容",                     NULL, 0, CMD_PRIO_MAX, false },
    { KEY_ENTER,    "換行", "從游標處換行 (Tab/Ctrl-I 亦可)", NULL, 0, CMD_PRIO_HIGH, false },
    { KEY_UP_DOWN,  "移動", "方向鍵、Home/End、PgUp/PgDn 移動游標", NULL, 0, CMD_PRIO_NAV, false },
    { Ctrl('K'),    "刪至行尾", "刪到這段結尾 (在段尾時接上下一段)", NULL, 0, CMD_PRIO_NORM, false },
    { Ctrl('Y'),    "刪段", "刪除游標所在的整段",           NULL, 0, CMD_PRIO_NORM, false },
    { Ctrl('C'),    "放棄", "放棄編輯並離開",               NULL, 0, CMD_PRIO_QUIT, false },
    { Ctrl('Z'),    "說明", "顯示操作說明",                 NULL, 0, CMD_PRIO_USAGE, false },
    { 0, NULL, NULL, NULL, 0, 0, false }
};

typedef struct {
    char *text;     // paragraphs separated by '\n'
    char *bak;      // text before the last edit, to undo one that does not fit
    int len;        // strlen(text)
    int size;       // bytes of text and of the output
    int cur;        // cursor, a byte offset in text
    int goal;       // column kept by Up/Down; -1 for none
    int width;      // columns of a row
    int max_rows;
    int nrows;
    int start[VTEXTAREA_MAX_ROWS + 1], end[VTEXTAREA_MAX_ROWS + 1];
    bool paragraphs;    // output the lines as typed, not the rows
} vta_t;

static int
vta_cb(const vta_t *t, int i)
{
    int n = (t->text[i] == '\n') ? 1 : mb_bytes(t->text + i);
    if (n < 1)
        n = 1;
    if (i + n > t->len)
        n = t->len - i;
    return n;
}

// Wraps the text into rows; stops counting once over max_rows.
static int
vta_layout(vta_t *t)
{
    const char *s = t->text;
    int n = 0, p = 0;

    while (n <= t->max_rows) {
        int pend = p;
        while (pend < t->len && s[pend] != '\n')
            pend++;
        int a = p;
        do {
            int i = a + mbs_wrap_row(s + a, pend - a, t->width);
            t->start[n] = a;
            t->end[n] = i;
            n++;
            a = i;
        } while (a < pend && n <= t->max_rows);
        if (pend >= t->len)
            break;
        p = pend + 1;
    }
    return t->nrows = n;
}

// A cursor at a soft break is shown at the start of the next row.
static int
vta_row(const vta_t *t, int cur)
{
    for (int r = 0; r < t->nrows; r++) {
        if (cur >= t->start[r] && cur < t->end[r])
            return r;
        if (cur == t->end[r] &&
            (r + 1 >= t->nrows || t->start[r + 1] != cur))
            return r;
    }
    return t->nrows - 1;
}

static int
vta_col(const vta_t *t, int r, int cur)
{
    return stream_width_n(t->text + t->start[r], cur - t->start[r]);
}

static int
vta_offset(const vta_t *t, int r, int col)
{
    int i = t->start[r], w = 0, last = i;
    while (i < t->end[r]) {
        int cw = mb_width(t->text + i);
        if (w + cw > col)
            return i;
        w += cw;
        last = i;
        i += vta_cb(t, i);
    }
    // The end of a soft wrapped row belongs to the next row.
    if (r + 1 < t->nrows && t->start[r + 1] == i)
        return last;
    return i;
}

static int
vta_prev(const vta_t *t, int cur)
{
    int i = 0, last = 0;
    while (i < cur) {
        last = i;
        i += vta_cb(t, i);
    }
    return last;
}

// Replaces text [a, b) with s; false (and no change) if it does not fit.
static bool
vta_splice(vta_t *t, int a, int b, const char *s, int n)
{
    int len0 = t->len, len = t->len - (b - a) + n;
    // Each soft break adds a byte to the output.
    if (len + t->max_rows >= t->size)
        return false;
    memcpy(t->bak, t->text, len0 + 1);
    memmove(t->text + a + n, t->text + b, len0 - b + 1);
    memcpy(t->text + a, s, n);
    t->len = len;
    if (vta_layout(t) > t->max_rows) {
        memcpy(t->text, t->bak, len0 + 1);
        t->len = len0;
        vta_layout(t);
        return false;
    }
    return true;
}

static void
vta_para(const vta_t *t, int cur, int *ps, int *pe)
{
    int a = cur, b = cur;
    while (a > 0 && t->text[a - 1] != '\n')
        a--;
    while (b < t->len && t->text[b] != '\n')
        b++;
    *ps = a;
    *pe = b;
}

// Plain text only: no control characters or escapes.
static int
vta_sanitize(char *s)
{
    char *d = s;
    for (const char *p = s; *p; p++) {
        unsigned char c = *p;
        if (c == '\t')
            c = ' ';
        else if ((c < 0x20 && c != '\n') || c == 0x7f)
            continue;
        *d++ = c;
    }
    *d = '\0';
    return d - s;
}

static int
vta_count_lines(const char *s)
{
    int n = 1;
    for (; *s; s++)
        if (*s == '\n')
            n++;
    return n;
}

// top: the first row of text; the prompt is above it.
static void
vta_draw(const vta_t *t, const char *prompt, const char *caption,
         const char *line_prefix, int pfx_w, int top, int x, int rows,
         const cmd_layer_t *layers)
{
    int y = top - vta_count_lines(prompt);
    for (const char *p = prompt; ; ) {
        const char *nl = strchrnul(p, '\n');
        move(y++, x);
        clrtoeol();
        outns(p, nl - p);
        outs(ANSI_RESET);
        if (!*nl)
            break;
        p = nl + 1;
    }

    for (int r = 0; r < rows; r++) {
        move(top + r, x);
        clrtoeol();
        if (pfx_w > 0 && r == 0)
            outs(line_prefix);
        else
            nblank(pfx_w);
        outc(' ');
        if (pfx_w == 0)
            outc(' ');
        int w = 0, fill = 0;
        if (r < t->nrows) {
            outs(VCLR_INPUT_FIELD);
            if (t->end[r] > t->start[r]) {
                outns(t->text + t->start[r], t->end[r] - t->start[r]);
                w = vta_col(t, r, t->end[r]);
            }
            if (r + 1 < t->nrows && t->start[r + 1] == t->end[r])
                fill = t->width + 1 - w;            // goes on in the next
            else if (t->end[r] < t->len && t->text[t->end[r]] == '\n')
                fill = 1;                           // the line break
            else if (!t->len)
                fill = 1;                           // where to type
            nblank(fill);
            outs(ANSI_RESET);
            // The end of the text: a plain blank keeps the rule apart from
            // it, e.g. when the screen is copied.
            if (!fill) {
                outc(' ');
                fill = 1;
            }
        }
        outs(VCLR_TEXTAREA_BLANK);
        for (int i = w + fill; i < t->width + 1; i++)
            outc('_');
        outs(ANSI_RESET);
    }

    char cap[STRLEN];
    snprintf(cap, sizeof(cap), "%s%d/%d ", caption, t->nrows, t->max_rows);
    vs_cmd_bar(VS_FOOTER, cap, layers);
}

// The lines as typed, without trailing blanks; runs of blank lines as one
// and none at either end.
static int
vta_output_lines(const vta_t *t, char *out_buf)
{
    const char *s = t->text, *end = t->text + t->len;
    int n = 0, blank = 0;
    while (s < end) {
        const char *eol = memchr(s, '\n', end - s);
        if (!eol)
            eol = end;
        const char *e = eol;
        while (e > s && e[-1] == ' ')
            e--;
        if (e == s) {
            blank = n > 0;
        } else {
            if (n > 0)
                out_buf[n++] = '\n';
            if (blank)
                out_buf[n++] = '\n';
            memcpy(out_buf + n, s, e - s);
            n += e - s;
            blank = 0;
        }
        s = eol + 1;
    }
    out_buf[n] = '\0';
    return n;
}

// Rows without soft breaks or trailing blanks, joined by '\n'.
static int
vta_output(const vta_t *t, char *out_buf)
{
    if (t->paragraphs)
        return vta_output_lines(t, out_buf);
    int end = t->nrows;
    while (end > 0 && t->end[end - 1] == t->start[end - 1])
        end--;
    int n = 0;
    for (int i = 0; i < end; i++) {
        int s = t->start[i], e = t->end[i];
        while (e > s && t->text[e - 1] == ' ')
            e--;
        if (i > 0)
            out_buf[n++] = '\n';
        memcpy(out_buf + n, t->text + s, e - s);
        n += e - s;
    }
    out_buf[n] = '\0';
    return n;
}

// Whether s has nothing to send: the output drops blanks and blank lines.
static bool
vta_is_blank(const char *s)
{
    for (; *s; s++)
        if (*s != ' ' && *s != '\n')
            return false;
    return true;
}

// Asks on row y (over the line prompt), so the text stays in sight.
static int
vta_ask(int y, int x, const char *msg)
{
    char buf[3];
    move(y, x);
    clrtoeol();
    outs(msg);
    vgets(buf, sizeof(buf), VGET_LOWERCASE);
    return (unsigned char)buf[0];
}

typedef struct {
    bool to_area;
    bool can_grow;  // the area has rows to go on in
    int width;      // columns of the line
    int cursor;
    int pending;    // the key that did not fit, typed on in the area
} vta_line_ctx_t;

static int
vta_line_peek(int key, VGET_RUNTIME *prt, void *instance)
{
    vta_line_ctx_t *ctx = (vta_line_ctx_t *)instance;
    if (key == KEY_TAB) {
        ctx->to_area = true;
        ctx->cursor = prt ? prt->icurr : -1;
        return VGETCB_END;
    }
    // Typing past the end of the line goes on in the area.
    char mb[8];
    int n;
    if (ctx->can_grow && prt && vkey_isprint(key) &&
        (n = mb_from_vkey(key, mb)) > 0) {
        mb[n] = '\0';
        if ((int)stream_width(prt->buf) + mb_width(mb) > ctx->width) {
            ctx->to_area = true;
            ctx->cursor = prt->icurr;
            ctx->pending = key;
            return VGETCB_END;
        }
    }
    return VGETCB_NONE;
}

// The single line mode, a plain vgets (with the input history).
// Returns 1 to send, 0 to give up, -1 to go on in the text area (*pending:
// a key to type there first, or 0).
static int
vta_line(vta_t *t, const char *prompt, const char *line_prefix, int pfx_w,
         int y, int x, int *pending)
{
    char line[SZ_COLS(STRLEN)];
    strlcpy(line, t->text, sizeof(line));
    int top = y < 0 ? b_lines - vta_count_lines(prompt) : y;
    int row = top;
    for (const char *p = prompt; ; ) {
        const char *nl = strchrnul(p, '\n');
        move(row++, x);
        clrtoeol();
        outns(p, nl - p);
        outs(ANSI_RESET);
        if (!*nl)
            break;
        p = nl + 1;
    }
    move(row, x);
    clrtoeol();
    outs(line_prefix);
    outs(pfx_w > 0 ? " " : "  ");

    vta_line_ctx_t ctx = { false, t->max_rows > 1, t->width, -1, 0 };
    VGET_CALLBACKS cbs = { NULL };
    cbs.peek = vta_line_peek;
    vgetstring_sz(line, sizeof(line), t->width + 1, 0, line, &cbs, &ctx);
    vta_sanitize(line);
    strlcpy(t->text, line, t->size);
    t->len = strlen(t->text);
    vta_layout(t);
    if (ctx.to_area) {
        t->cur = (ctx.cursor >= 0 && ctx.cursor <= t->len) ?
            ctx.cursor : t->len;
        *pending = ctx.pending;
        return -1;
    }
    if (vta_is_blank(line))
        return 0;
    return vta_ask(row - 1, x, "確定要送出嗎？[y/N]: ") == 'y';
}

int
vtextarea_rows(const char *text, int width)
{
    vta_t t = {0};
    t.text = (char *)text;
    t.len = strlen(text);
    t.width = width;
    t.max_rows = VTEXTAREA_MAX_ROWS;
    return vta_layout(&t);
}

int
vtextarea(char *out_buf, size_t out_bufsz, const vtextarea_opts_t *opts)
{
    static const vtextarea_opts_t defaults = { NULL };
    if (!opts)
        opts = &defaults;
    const char *prompt = opts->prompt;
    const char *footer_prefix = opts->caption;
    const char *line_prefix = opts->line_prefix;
    int max_lines = opts->max_rows, line_len = opts->width;
    int x = opts->x > 0 ? opts->x : 0;

    if (!out_buf || out_bufsz < 2)
        return 0;
    if (!prompt || !*prompt)
        prompt = ANSI_COLOR(1;36) "請輸入內容" ANSI_RESET
                 " (Enter換行, ^Y刪行, ^X送出, ^C取消)";
    if (!footer_prefix || !*footer_prefix)
        footer_prefix = " 編輯留言 ";
    if (!line_prefix)
        line_prefix = "";

    int prompt_lines = vta_count_lines(prompt);
    // From the bottom, or from row y; the footer takes b_lines.
    int y = (opts->y > 0 && opts->y < b_lines) ? opts->y : -1;
    int room = (y < 0 ? b_lines : b_lines - y) - prompt_lines;
    if (max_lines <= 0 || max_lines > VTEXTAREA_MAX_ROWS)
        max_lines = VTEXTAREA_MAX_ROWS;
    if (max_lines > room)
        max_lines = room;
    if (max_lines < 1)
        max_lines = 1;

    int pfx_w = *line_prefix ? stream_width(line_prefix) : 0;
    int text_col = x + (pfx_w > 0 ? pfx_w + 1 : 2);
    // A column for the line break of a full row, and the last one left.
    int avail = (t_columns > 0 ? t_columns : 80) - text_col - 2;
    if (line_len <= 0 || line_len > STRLEN - 3)
        line_len = STRLEN - 3;
    if (line_len > avail)
        line_len = avail;
    if (line_len < 2)
        line_len = 2;

    vta_t t = {0};
    t.size = (int)out_bufsz;
    t.text = (char *)calloc(2, out_bufsz);
    if (!t.text)
        return 0;
    t.bak = t.text + out_bufsz;
    t.width = line_len;
    t.max_rows = max_lines;
    t.paragraphs = opts->paragraphs;
    t.goal = -1;

    strlcpy(t.text, out_buf, out_bufsz);
    t.len = vta_sanitize(t.text);
    while (t.len > 0 && t.text[t.len - 1] == '\n')
        t.text[--t.len] = '\0';
    if (t.len + t.max_rows >= t.size) {
        t.len = t.size - t.max_rows - 1;
        t.text[t.len > 0 ? t.len : 0] = '\0';
        mbs_safe_trim(t.text);
        t.len = strlen(t.text);
    }
    if (vta_layout(&t) > t.max_rows) {
        t.len = t.end[t.max_rows - 1];
        t.text[t.len] = '\0';
        vta_layout(&t);
    }
    t.cur = t.len;

    cmd_layer_t layers[] = {
        { multiline_cmds, NULL },
        { NULL, NULL }
    };
    VREFSCR scr = vscr_save();
    int rows = VTA_MIN_ROWS;
    int ret = 0;

    if (opts->line_prompt && *opts->line_prompt && !strchr(t.text, '\n')) {
        const char *lp = opts->line_prompt;
        int pending = 0;
        int r = vta_line(&t, lp, line_prefix, pfx_w, y, x, &pending);
        if (r >= 0) {
            ret = r ? vta_output(&t, out_buf) : 0;
            goto done;
        }
        char mb[8];
        int n = pending ? mb_from_vkey(pending, mb) : 0;
        if (n > 0 && vta_splice(&t, t.cur, t.cur, mb, n))
            t.cur += n;
        // Clean up what the area does not cover.
        if (y < 0 && vta_count_lines(lp) > rows + prompt_lines) {
            vscr_restore(scr);
            scr = vscr_save();
        }
    }

    while (1) {
        if (rows < t.nrows + 1)
            rows = t.nrows + 1;
        if (rows > t.max_rows)
            rows = t.max_rows;
        int top = y < 0 ? b_lines - rows : y + prompt_lines;
        vta_draw(&t, prompt, footer_prefix, line_prefix, pfx_w, top, x, rows,
                 layers);

        int r = vta_row(&t, t.cur);
        move(top + r, text_col + vta_col(&t, r, t.cur));

        int key = vkey(), goal = -1;
        int a, b;

        if (key == KEY_MOUSE) {
            const vtkbd_mouse_t *m = vkey_get_mouse();
            if (!m || m->is_motion || m->is_release)
                continue;
            if (m->button == MOUSE_BTN_WHEEL_UP)
                key = KEY_UP;
            else if (m->button == MOUSE_BTN_WHEEL_DOWN)
                key = KEY_DOWN;
            else if (m->button != MOUSE_BTN_LEFT)
                continue;
            else if (m->y == b_lines) {
                key = cmd_bar_find_hotspot_key(m->y, m->x, layers);
                if (!key)
                    continue;
            } else if (m->y >= top && m->y < top + rows) {
                int mr = m->y - top;
                t.cur = (mr < t.nrows) ?
                    vta_offset(&t, mr, m->x > text_col ? m->x - text_col : 0) :
                    t.len;
                t.goal = -1;
                continue;
            } else
                continue;
        }

        switch (key) {
        case KEY_LEFT: case Ctrl('B'):
            if (t.cur > 0)
                t.cur = vta_prev(&t, t.cur);
            else
                bell();
            break;

        case KEY_RIGHT: case Ctrl('F'):
            if (t.cur < t.len)
                t.cur += vta_cb(&t, t.cur);
            else
                bell();
            break;

        case KEY_UP: case KEY_DOWN:
            goal = t.goal >= 0 ? t.goal : vta_col(&t, r, t.cur);
            if (key == KEY_UP ? r > 0 : r + 1 < t.nrows)
                t.cur = vta_offset(&t, key == KEY_UP ? r - 1 : r + 1, goal);
            else
                bell();
            break;

        case KEY_HOME: case Ctrl('A'):
            t.cur = t.start[r];
            break;

        case KEY_END: case Ctrl('E'):
            t.cur = vta_offset(&t, r, t.width);
            break;

        case KEY_PGUP:
            t.cur = 0;
            break;

        case KEY_PGDN:
            t.cur = t.len;
            break;

        case KEY_BS: case 0x7f:
            if (t.cur == 0) {
                bell();
                break;
            }
            a = vta_prev(&t, t.cur);
            if (vta_splice(&t, a, t.cur, "", 0))
                t.cur = a;
            else
                bell();
            break;

        case KEY_DEL: case Ctrl('D'):
            if (t.cur >= t.len ||
                !vta_splice(&t, t.cur, t.cur + vta_cb(&t, t.cur), "", 0))
                bell();
            break;

        case Ctrl('K'):
            vta_para(&t, t.cur, &a, &b);
            if (t.cur == b)
                b = (b < t.len) ? b + 1 : b;    // join the next paragraph
            if (b == t.cur || !vta_splice(&t, t.cur, b, "", 0))
                bell();
            break;

        case Ctrl('Y'):
            vta_para(&t, t.cur, &a, &b);
            if (b < t.len)
                b++;
            else if (a > 0)
                a--;
            if (a == b || !vta_splice(&t, a, b, "", 0))
                bell();
            else
                t.cur = a;
            break;

        case KEY_TAB: case KEY_ENTER:
            if (vta_splice(&t, t.cur, t.cur, "\n", 1))
                t.cur++;
            else
                bell();
            break;

        case Ctrl('Z'): case KEY_F1: {
            screen_backup_t old_screen;
            scr_dump(&old_screen);
            cmd_show_help_layers(footer_prefix, layers);
            scr_restore(&old_screen);
            break;
        }

        case KEY_ESC: case Ctrl('C'):
            if (!vta_is_blank(t.text) && vans("確定要放棄嗎？[y/N]: ") != 'y')
                break;
            goto done;

        case Ctrl('X'): {
            int ans = vta_is_blank(t.text) ? 'q' :
                vans("確定要送出嗎? (Y/S)送出 [N/E]繼續編輯 (Q/A)放棄: ");
            if (ans == 'q' || ans == 'a')
                goto done;
            if (ans != 'y' && ans != 's')
                break;
            ret = vta_output(&t, out_buf);
            goto done;
        }

        default:
            if (vkey_isprint(key)) {
                char mb[8];
                int n = mb_from_vkey(key, mb);
                if (n > 0 && vta_splice(&t, t.cur, t.cur, mb, n))
                    t.cur += n;
                else
                    bell();
            }
            break;
        }
        t.goal = goal;
    }

done:
    free(t.text);
    vscr_restore(scr);
    return ret;
}
