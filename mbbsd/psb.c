#include "bbs.h"
#include "bof_svc.h"
#include "comments.h"
#include "content.h"
#include "daemons.h"
#include "psb.h"
#include <sys/time.h>

// Page & Service Browser
//
// A generic framework for displaying pre-generated data by a simplified
// page-view user interface to support various services.
//
// Author: Hung-Te Lin (piaip)
// --------------------------------------------------------------------------
// Copyright (c) 2010 Hung-Te Lin <piaip@csie.ntu.edu.tw>
// All rights reserved.
// Distributed under BSD license (GPL compatible).
//
// Redistribution and use in source and binary forms, with or without
// modification, are permitted provided that the following conditions are met:
//
//   * Redistributions of source code must retain the above copyright
//     notice, this list of conditions and the following disclaimer.
//   * Redistributions in binary form must reproduce the above copyright
//     notice, this list of conditions and the following disclaimer in the
//     documentation and/or other materials provided with the distribution.
// --------------------------------------------------------------------------

static int
psb_default_header(PSB_CTX *ctx GCC_UNUSED) {
    vs_draw_hdr2("P&S Browser", BBSNAME);
    return 0;
}

static int
psb_default_footer(PSB_CTX *ctx GCC_UNUSED) {
    vs_footer("頁面瀏覽",
              " (↑/↓/PgUp/PgDn/0-9)移動 (Enter/→)選擇 \t(q/←)離開");
    return 0;
}

static int
psb_default_renderer(int i, PSB_CTX *ctx) {
    prints("   %s(Demo) %5d / %5d Item", (i == ctx->cmd.curr) ? "*" : " ", i, ctx->cmd.total);
    return 0;
}

static int
psb_default_cursor(int y, PSB_CTX *ctx GCC_UNUSED) {
    cursor_show(y, 0);
    return 0;
}

static bool
psb_default_cursor_clear(int y, PSB_CTX *ctx GCC_UNUSED) {
    return cursor_clear(y, 0);
}

///////////////////////////////////////////////////////////////////////////
// Layer 0: PSB Base Navigation Commands

static int
psb_cmd_quit(cmd_ctx_t *ctx) {
    ctx->quit = true;
    return 0;
}

static int
psb_cmd_home(cmd_ctx_t *ctx) {
    ctx->curr = 0;
    return 0;
}

static int
psb_cmd_end(cmd_ctx_t *ctx) {
    ctx->curr = (ctx->total > 0) ? ctx->total - 1 : 0;
    return 0;
}

static int
psb_cmd_pgup(cmd_ctx_t *ctx) {
    if (ctx->rows > 0 && ctx->curr / ctx->rows > 0)
        ctx->curr -= ctx->rows;
    else
        ctx->curr = 0;
    return 0;
}

static int
psb_cmd_pgdn(cmd_ctx_t *ctx) {
    if (ctx->rows > 0 && ctx->curr + ctx->rows < ctx->total)
        ctx->curr += ctx->rows;
    else
        ctx->curr = (ctx->total > 0) ? ctx->total - 1 : 0;
    return 0;
}

int
psb_cmd_up(cmd_ctx_t *ctx) {
    if (ctx->curr > 0)
        ctx->curr--;
    else if (ctx->wrap && ctx->total > 0)
        ctx->curr = ctx->total - 1;
    return 0;
}

int
psb_cmd_down(cmd_ctx_t *ctx) {
    if (ctx->curr + 1 < ctx->total)
        ctx->curr++;
    else if (ctx->wrap)
        ctx->curr = 0;
    return 0;
}

static int
psb_cmd_num(cmd_ctx_t *ctx) {
    int key = ctx->key;
    if (key >= '0' && key <= '9') {
        int newval = search_num(key, ctx->total);
        ctx->redraw_footer_lines = 1;
        if (newval >= 0 && newval < ctx->total)
            ctx->curr = newval;
        return 0;
    }
    return PSB_NA;
}

const cmd_t psb_base_cmds[] = {
    { KEY_UP, NULL, "向上移動一列", psb_cmd_up, 0, CMD_PRIO_NONE, true },
    { KEY_DOWN, NULL, "向下移動一列", psb_cmd_down, 0, CMD_PRIO_NONE, true },
    { 'k', NULL, NULL, psb_cmd_up, 0, CMD_PRIO_NONE, true },
    { 'p', NULL, NULL, psb_cmd_up, 0, CMD_PRIO_NONE, true },
    { Ctrl('P'), NULL, NULL, psb_cmd_up, 0, CMD_PRIO_NONE, true },
    { 'j', NULL, NULL, psb_cmd_down, 0, CMD_PRIO_NONE, true },
    { 'n', NULL, NULL, psb_cmd_down, 0, CMD_PRIO_NONE, true },
    { Ctrl('N'), NULL, NULL, psb_cmd_down, 0, CMD_PRIO_NONE, true },
    { KEY_PGUP, "上頁", "向上翻一頁", psb_cmd_pgup, 0, CMD_PRIO_NAV, true },
    { KEY_PGDN, "下頁", "向下翻一頁", psb_cmd_pgdn, 0, CMD_PRIO_NAV, true },
    { ' ', NULL, NULL, psb_cmd_pgdn, 0, CMD_PRIO_NONE, true },
    { Ctrl('B'), NULL, NULL, psb_cmd_pgup, 0, CMD_PRIO_NONE, true },
    { 'P', NULL, NULL, psb_cmd_pgup, 0, CMD_PRIO_NONE, true },
    { Ctrl('F'), NULL, NULL, psb_cmd_pgdn, 0, CMD_PRIO_NONE, true },
    { 'N', NULL, NULL, psb_cmd_pgdn, 0, CMD_PRIO_NONE, true },
    { KEY_HOME, NULL, "移至第一筆", psb_cmd_home, 0, CMD_PRIO_NONE, true },
    { '0', NULL, NULL, psb_cmd_home, 0, CMD_PRIO_NONE, true },
    { KEY_END, NULL, "移至最後一筆", psb_cmd_end, 0, CMD_PRIO_NONE, true },
    { '$', NULL, NULL, psb_cmd_end, 0, CMD_PRIO_NONE, true },
    { '1', "跳號", "輸入編號跳轉", psb_cmd_num, 0, CMD_PRIO_NAV, true },
    { '2', NULL, NULL, psb_cmd_num, 0, CMD_PRIO_NONE, true },
    { '3', NULL, NULL, psb_cmd_num, 0, CMD_PRIO_NONE, true },
    { '4', NULL, NULL, psb_cmd_num, 0, CMD_PRIO_NONE, true },
    { '5', NULL, NULL, psb_cmd_num, 0, CMD_PRIO_NONE, true },
    { '6', NULL, NULL, psb_cmd_num, 0, CMD_PRIO_NONE, true },
    { '7', NULL, NULL, psb_cmd_num, 0, CMD_PRIO_NONE, true },
    { '8', NULL, NULL, psb_cmd_num, 0, CMD_PRIO_NONE, true },
    { '9', NULL, NULL, psb_cmd_num, 0, CMD_PRIO_NONE, true },
    { KEY_LEFT, "離開", "離開本畫面", psb_cmd_quit, 0, CMD_PRIO_QUIT },
    { 'q', NULL, NULL, psb_cmd_quit, 0, CMD_PRIO_NONE },
    { 'Q', NULL, NULL, psb_cmd_quit, 0, CMD_PRIO_NONE },
    { 0, NULL, NULL, NULL, 0, CMD_PRIO_NONE }
};

///////////////////////////////////////////////////////////////////////////
// Layer 1: BBS Global Common Commands

static int
bbs_cmd_za(cmd_ctx_t *ctx) {
    if (ZA_Select())
        ctx->quit = true;
    else
        ctx->redraw = true;
    return 0;
}

static int
bbs_cmd_za_mail(cmd_ctx_t *ctx) {
    if (currstat == RMAIL) {
        ctx->reload = true;
        ctx->redraw = true;
        return 0;
    }
    if (ZA_Set('m'))
        ctx->quit = true;
    return 0;
}

static int
bbs_cmd_help(cmd_ctx_t *ctx) {
    if (!ctx->active_layers)
        return PSB_NA;
    screen_backup_t old_screen;
    scr_dump(&old_screen);
    int sel_key = cmd_show_help_layers(ctx->caption, ctx->active_layers);
    scr_restore(&old_screen);
    if (sel_key == 'h' || sel_key == 'H') {
        if (IS_ENABLED(CONFIG_ANGEL) &&
            HasBasicUserPerm(PERM_ACCEPTED) &&
            strcmp(cuser.myangel, "-") != 0) {
            CallAngel();
        }
        ctx->redraw = true;
        return 0;
    }
    if (sel_key > 0 && sel_key != ctx->key) {
        ctx->key = sel_key;
        ctx->redispatch = true;
        return 0;
    }
    ctx->redraw = true;
    return 0;
}

static int
bbs_cmd_ctrl_u(cmd_ctx_t *ctx) {
    if (currutmp && currutmp->mode != EDITING && currutmp->mode != LUSERS && currutmp->mode) {
        t_users();
        ctx->redraw = true;
    }
    return 0;
}

static int
bbs_cmd_ctrl_r(cmd_ctx_t *ctx) {
    chat_ui_message();
    ctx->redraw = true;
    return 0;
}

const cmd_t bbs_global_cmds[] = {
    { 'h', "說明", "顯示操作說明", bbs_cmd_help, 0, CMD_PRIO_USAGE },
    { 'H', NULL, NULL, bbs_cmd_help, 0, CMD_PRIO_NONE },
    { '?', NULL, NULL, bbs_cmd_help, 0, CMD_PRIO_NONE },
    { Ctrl('Z'), "隨處切換(ZA)", "快速切換到文章列表、分類、信箱、使用者名單等", bbs_cmd_za, PERM_BASIC, CMD_PRIO_NONE },
    { Ctrl('U'), "線上使用者", "查看線上使用者名單", bbs_cmd_ctrl_u, PERM_ACCEPTED, CMD_PRIO_NONE },
    { Ctrl('R'), "回應訊息", "即時回應剛收到的訊息", bbs_cmd_ctrl_r, 0, CMD_PRIO_NONE },
    { 0, NULL, NULL, bbs_cmd_za_mail, PERM_BASIC, CMD_PRIO_NONE },
    { 0, NULL, NULL, NULL, 0, CMD_PRIO_NONE }
};

///////////////////////////////////////////////////////////////////////////
// Layer Dispatch, Help & Footer Rendering Engine

static void
psb_key_name(int key, char *buf, size_t sz) {
    switch (key) {
        case KEY_ENTER:
        case KEY_LF:    strlcpy(buf, "Enter", sz); break;
        case KEY_RIGHT: strlcpy(buf, "→", sz); break;
        case KEY_LEFT:  strlcpy(buf, "←", sz); break;
        case KEY_UP:    strlcpy(buf, "↑", sz); break;
        case KEY_DOWN:  strlcpy(buf, "↓", sz); break;
        case KEY_UP_DOWN: strlcpy(buf, "↑/↓", sz); break;
        case KEY_PGUP:  strlcpy(buf, "PgUp", sz); break;
        case KEY_PGDN:  strlcpy(buf, "PgDn", sz); break;
        case KEY_HOME:  strlcpy(buf, "Home", sz); break;
        case KEY_END:   strlcpy(buf, "End", sz); break;
        case KEY_INS:   strlcpy(buf, "Ins", sz); break;
        case KEY_DEL:   strlcpy(buf, "DEL", sz); break;
        case KEY_BS:    strlcpy(buf, "BS", sz); break;
        case KEY_TAB:   strlcpy(buf, "Tab", sz); break;
        case KEY_STAB:  strlcpy(buf, "S-Tab", sz); break;
        case KEY_ESC:   strlcpy(buf, "ESC", sz); break;
        case ' ':       strlcpy(buf, "Space", sz); break;
        default:
            if (key >= KEY_F1 && key <= KEY_F12)
                snprintf(buf, sz, "F%d", key - KEY_F1 + 1);
            else if (key >= 1 && key <= 31)
                snprintf(buf, sz, "^%c", key + 'A' - 1);
            else if (key >= 32 && key <= 126)
                snprintf(buf, sz, "%c", key);
            else if ((key & 0xff00) == KEY_ESC_PREFIX) {
                if ((key & 0xff) == ' ')
                    strlcpy(buf, "Esc-Space", sz);
                else
                    snprintf(buf, sz, "Esc-%c", key & 0xff);
            } else
                snprintf(buf, sz, "0x%x", key);
            break;
    }
}

bool
psb_check_perm(int perm) {
    if (!perm)
        return true;
    if (PERM_IS_CAN(perm))
        return user_may(PERM_CAN_WHAT(perm));
    if ((perm & PERM_BM) && CBRD_IS_BM())
        return true;
    if ((perm & PERM_GROUP_OP) && CBRD_IS_GROUP_OP())
        return true;
    if ((perm & PERM_GROUP_LEAD) && CBRD_IS_GROUP_LEAD())
        return true;
    perm &= ~(PERM_BM | PERM_GROUP_OP | PERM_GROUP_LEAD);
    if (!perm)
        return false;
    return HasBasicUserPerm(perm);
}

static bool
psb_is_key_seen(const int *seen, int n_seen, int key) {
    int i;
    for (i = 0; i < n_seen; i++)
        if (seen[i] == key)
            return true;
    return false;
}

typedef struct {
    const cmd_t *cmd;
    int keys[16];
    int n_keys;
    int order;
} psb_help_item_t;

static void
psb_help_format_keys(const psb_help_item_t *item, char *buf, size_t sz) {
    if (item->n_keys == 1) {
        psb_key_name(item->keys[0], buf, sz);
        return;
    }
    if ((item->keys[0] == '0' || item->keys[0] == '1') &&
        item->n_keys >= 9 && item->keys[item->n_keys - 1] == '9') {
        snprintf(buf, sz, "%c-9", item->keys[0]);
        return;
    }
    if (item->keys[0] == KEY_ESC_KEY('0') &&
        item->n_keys >= 10 && item->keys[item->n_keys - 1] == KEY_ESC_KEY('9')) {
        strlcpy(buf, "Esc-0..9", sz);
        return;
    }
    buf[0] = '\0';
    for (int i = 0; i < item->n_keys; i++) {
        if (item->keys[i] == '1' && i + 8 < item->n_keys && item->keys[i + 8] == '9') {
            if (buf[0] != '\0')
                strlcat(buf, "/", sz);
            strlcat(buf, "1-9", sz);
            i += 8;
            continue;
        }
        char kbuf[16];
        psb_key_name(item->keys[i], kbuf, sizeof(kbuf));
        if (buf[0] != '\0')
            strlcat(buf, "/", sz);
        strlcat(buf, kbuf, sz);
    }
}

static void
psb_help_print_row(const psb_help_item_t *item) {
    char kbuf[64], itembuf[96];
    psb_help_format_keys(item, kbuf, sizeof(kbuf));
    if (item->cmd->label)
        snprintf(itembuf, sizeof(itembuf), "(%s) %s", kbuf, item->cmd->label);
    else
        snprintf(itembuf, sizeof(itembuf), "(%s)", kbuf);
    int pad = 28 - stream_width(itembuf);
    prints("  %s%*s  %s\n", itembuf, pad > 0 ? pad : 0, "",
           item->cmd->helpstr ? item->cmd->helpstr : "");
}

typedef struct {
    int y;
    int x_start;
    int x_end;
    int key;
    const cmd_t *cmd;
} cmd_bar_hotspot_t;

#define MAX_CMD_BAR_HOTSPOTS 64

typedef struct {
    cmd_bar_hotspot_t items[MAX_CMD_BAR_HOTSPOTS];
    int n_items;
    const cmd_t *layer_cmds[PSB_MAX_CMD_LAYERS];
    int n_layer_cmds;
} cmd_bar_hotspot_state_t;

static cmd_bar_hotspot_state_t *hs_state = NULL;

static inline int
clamp_int(int val, int vmin, int vmax) {
    if (val < vmin) return vmin;
    if (val > vmax) return vmax;
    return val;
}

static int
cmd_bar_find_key_at(int y, int x) {
    if (!hs_state)
        return 0;
    int n = hs_state->n_items;
    if (n > MAX_CMD_BAR_HOTSPOTS) n = MAX_CMD_BAR_HOTSPOTS;
    for (int i = 0; i < n; i++) {
        const cmd_bar_hotspot_t *hs = &hs_state->items[i];
        if (hs->y == y && x >= hs->x_start && x < hs->x_end)
            return hs->key;
    }
    return 0;
}

void
cmd_bar_set_hotspots_enabled(bool enabled) {
    if (enabled) {
        if (!hs_state)
            hs_state = (cmd_bar_hotspot_state_t *)calloc(1, sizeof(cmd_bar_hotspot_state_t));
    } else {
        if (hs_state) {
            free(hs_state);
            hs_state = NULL;
        }
    }
}

static void
cmd_bar_add_hotspot(int y, int x_start, int x_end, int key, const cmd_t *cmd) {
    if (!hs_state || y < 0 || x_end <= x_start || hs_state->n_items >= MAX_CMD_BAR_HOTSPOTS)
        return;
    cmd_bar_hotspot_t *hs = &hs_state->items[hs_state->n_items++];
    hs->y = y;
    hs->x_start = x_start;
    hs->x_end = x_end;
    hs->key = key;
    hs->cmd = cmd;
}

void
cmd_bar_clear_hotspots(void) {
    if (!hs_state)
        return;
    hs_state->n_items = 0;
    hs_state->n_layer_cmds = 0;
}

void
cmd_bar_clear_row_hotspots(int y) {
    if (!hs_state)
        return;
    if (hs_state->n_items < 0 || hs_state->n_items > MAX_CMD_BAR_HOTSPOTS) {
        hs_state->n_items = 0;
        return;
    }
    int dst = 0;
    for (int i = 0; i < hs_state->n_items; i++) {
        if (hs_state->items[i].y != y)
            hs_state->items[dst++] = hs_state->items[i];
    }
    hs_state->n_items = dst;
}

void
cmd_bar_register_newmail_hotspot(int x_start, int x_end) {
    if (!hs_state)
        return;
    cmd_bar_clear_row_hotspots(0);
    for (const cmd_t *c = bbs_global_cmds; c->key || c->func; c++) {
        if (c->func == bbs_cmd_za_mail) {
            cmd_bar_add_hotspot(0, x_start, x_end, 0, c);
            break;
        }
    }
}

void
cmd_bar_register_custom_hotspot(int y, int x_start, int x_end, int key, const cmd_t *layer_cmd) {
    if (!hs_state)
        return;
    const cmd_t *matched_cmd = NULL;
    if (layer_cmd) {
        if (hs_state->n_layer_cmds < PSB_MAX_CMD_LAYERS) {
            bool found = false;
            for (int i = 0; i < hs_state->n_layer_cmds; i++) {
                if (hs_state->layer_cmds[i] == layer_cmd) {
                    found = true;
                    break;
                }
            }
            if (!found)
                hs_state->layer_cmds[hs_state->n_layer_cmds++] = layer_cmd;
        }
        for (const cmd_t *c = layer_cmd; c->key || c->func; c++) {
            if (c->key == key) {
                matched_cmd = c;
                break;
            }
        }
    }
    cmd_bar_add_hotspot(y, x_start, x_end, key, matched_cmd);
}

bool
cmd_bar_get_hotspot_rect(int y, int x, int *out_x_start, int *out_x_end) {
    if (!hs_state)
        return false;
    int n = hs_state->n_items;
    if (n > MAX_CMD_BAR_HOTSPOTS) n = MAX_CMD_BAR_HOTSPOTS;
    for (int i = 0; i < n; i++) {
        const cmd_bar_hotspot_t *hs = &hs_state->items[i];
        if (hs->y == y && x >= hs->x_start && x < hs->x_end) {
            if (out_x_start) *out_x_start = hs->x_start;
            if (out_x_end)   *out_x_end   = hs->x_end;
            return true;
        }
    }
    return false;
}

int
cmd_bar_cmd_raw_width(const cmd_t *cmd, const char *alt_key_name) {
    if (!cmd)
        return 0;
    char kbuf[16];
    if (alt_key_name)
        strlcpy(kbuf, alt_key_name, sizeof(kbuf));
    else
        psb_key_name(cmd->key, kbuf, sizeof(kbuf));
    int kw = stream_width(kbuf);
    int lw = cmd->label ? stream_width(cmd->label) : 0;
    return 2 + kw + lw;
}

int
cmd_bar_cmd_width(const cmd_t *cmd, int row_bit GCC_UNUSED, const char *alt_key_name) {
    if (!cmd)
        return 0;
    return 1 + cmd_bar_cmd_raw_width(cmd, alt_key_name);
}

void
cmd_bar_draw_cmd_ex(int line, int row_bit, const cmd_t *cmd, const char *alt_key_name, bool need_space) {
    if (!cmd)
        return;
    char kbuf[16];
    if (alt_key_name)
        strlcpy(kbuf, alt_key_name, sizeof(kbuf));
    else
        psb_key_name(cmd->key, kbuf, sizeof(kbuf));

    if (need_space)
        outc(' ');

    int start_x = vgetx();
    if (row_bit == VS_FOOTER) {
        outs(VCLR_FOOTER_QUOTE "(");
        outs(kbuf);
        outs(")" VCLR_FOOTER);
    } else {
        outc('[');
        outs(kbuf);
        outc(']');
    }
    if (cmd->label)
        outs(cmd->label);
    int end_x = vgetx();
    cmd_bar_add_hotspot(line, start_x, end_x, cmd->key, cmd);
}

void
cmd_bar_draw_cmd(int line, int row_bit, const cmd_t *cmd, const char *alt_key_name) {
    cmd_bar_draw_cmd_ex(line, row_bit, cmd, alt_key_name, true);
}

static int last_wheel_y = -1;
static struct timeval last_wheel_tv;
static bool wheel_is_touch = false;

static int
psb_wheel_cursor_key(const vtkbd_mouse_t *m, bool is_single_page) {
    struct timeval now;
    gettimeofday(&now, NULL);
    long elapsed_ms = 1000;
    if (last_wheel_tv.tv_sec != 0 && (now.tv_sec - last_wheel_tv.tv_sec) < 2) {
        elapsed_ms = (now.tv_sec - last_wheel_tv.tv_sec) * 1000 +
                     (now.tv_usec - last_wheel_tv.tv_usec) / 1000;
    }
    last_wheel_tv = now;

    if (elapsed_ms >= 350) {
        wheel_is_touch = false;
    } else if (last_wheel_y >= 0 && m->y != last_wheel_y) {
        wheel_is_touch = true;
    }

    int key;
    if (is_single_page && wheel_is_touch) {
        // Coordinate is changing within gesture: Touch scroll!
        // Inverse scroll on single page: swipe up -> KEY_UP, swipe down -> KEY_DOWN
        key = (m->button == MOUSE_BTN_WHEEL_UP) ? KEY_DOWN : KEY_UP;
    } else {
        // Stationary coordinates: physical mouse wheel
        key = (m->button == MOUSE_BTN_WHEEL_UP) ? KEY_UP : KEY_DOWN;
    }

    last_wheel_y = m->y;
    return key;
}


static int
cmd_show_help_layers_inner(const char *caption, const psb_help_item_t *items, int count) {
    int curr = 0;
    int base = 0;
    int old_base = -1;
    int rows = 1;

    while (1) {
        int new_rows = t_lines - 3;
        if (new_rows < 1)
            new_rows = 1;
        if (new_rows != rows) {
            rows = new_rows;
            old_base = -1;
        }

        if (curr >= count)
            curr = count - 1;
        if (curr < 0)
            curr = 0;
        if (curr < base || curr >= base + rows)
            base = (curr / rows) * rows;

        const char *angel_hint = "";
        if (IS_ENABLED(CONFIG_ANGEL) &&
            HasBasicUserPerm(PERM_ACCEPTED) &&
            strcmp(cuser.myangel, "-") != 0) {
            angel_hint = " (h)小天使";
        }
        if (base != old_base) {
            int total_pages = (count + rows - 1) / rows;
            int curr_page = (base / rows) + 1;
            char pagebuf[32] = "";
            int page_len = 0;
            if (total_pages > 1) {
                snprintf(pagebuf, sizeof(pagebuf), " [第 %d/%d 頁]", curr_page, total_pages);
                page_len = stream_width(pagebuf);
            }
            char clean_cap[64] = "操作說明";
            if (caption) {
                while (*caption == ' ') caption++;
                strlcpy(clean_cap, caption, sizeof(clean_cap));
                int clen = strlen(clean_cap);
                while (clen > 0 && clean_cap[clen - 1] == ' ')
                    clean_cap[--clen] = '\0';
            }
            cmd_bar_clear_hotspots();
            vs_header(clean_cap, "操作說明 (Help)", NULL, NULL);
            move(1, 0);
            vbar(ANSI_REVERSE "  按鍵 / 標籤                   功能說明");
            for (int i = 0; i < rows && base + i < count; i++) {
                move(2 + i, 0);
                psb_help_print_row(&items[base + i]);
            }

            const char *capbuf = "操作說明";
            int cap_len = vs_footer_caption_width(capbuf);

            cmd_t core[4];
            int n_core = 0;
            if (total_pages > 1) {
                core[n_core++] = (cmd_t){ .key = KEY_PGUP, .label = "上頁" };
                core[n_core++] = (cmd_t){ .key = KEY_PGDN, .label = "下頁" };
            }
            core[n_core++] = (cmd_t){ .key = KEY_ENTER, .label = "執行" };
            if (angel_hint[0])
                core[n_core++] = (cmd_t){ .key = 'h', .label = "小天使" };

            static const cmd_t exit_cmd = { .key = 'q', .label = "離開" };
            int tail_w = cmd_bar_cmd_width(&exit_cmd, VS_FOOTER, "q/←");
            int avail = SAFE_MAX_COL - cap_len - page_len - tail_w;

            int core_len = 0;
            for (int i = 0; i < n_core; i++)
                core_len += cmd_bar_cmd_width(&core[i], VS_FOOTER, NULL);

            cmd_t btns[6];
            int n_btns = 0;
            static const cmd_t nav_btns[] = {
                { .key = KEY_UP, .label = "上移" },
                { .key = KEY_DOWN, .label = "下移" },
            };
            int nav_len = cmd_bar_cmd_width(&nav_btns[0], VS_FOOTER, NULL) +
                          cmd_bar_cmd_width(&nav_btns[1], VS_FOOTER, NULL);
            if (core_len + nav_len <= avail) {
                btns[n_btns++] = nav_btns[0];
                btns[n_btns++] = nav_btns[1];
            }
            for (int i = 0; i < n_core; i++)
                btns[n_btns++] = core[i];

            move(b_lines, 0);
            clrtoeol();
            vs_footer_draw_caption(capbuf);
            outs(VCLR_FOOTER);
            if (page_len > 0)
                outs(pagebuf);
            for (int i = 0; i < n_btns; i++) {
                cmd_bar_draw_cmd(b_lines, VS_FOOTER, &btns[i], NULL);
            }

            int target_x = SAFE_MAX_COL - tail_w;
            int cur_x = vgetx();
            if (target_x > cur_x)
                nblank(target_x - cur_x);
            cmd_bar_draw_cmd(b_lines, VS_FOOTER, &exit_cmd, "q/←");

            cur_x = vgetx();
            if (cur_x < SAFE_MAX_COL)
                nblank(SAFE_MAX_COL - cur_x);
            outc(' ');
            outs(ANSI_RESET);
            old_base = base;
        }

        int vis = count - base;
        if (vis > rows) vis = rows;
        if (vis < 0) vis = 0;
        vs_locator_set_bounds(2, 2 + vis);
        int ch = cursor_key(2 + curr - base, 0);
        vs_locator_set_bounds(-1, -1);
        if (ch != KEY_MOUSE)
            vs_locator_reset_hover();

dispatch_key:
        switch (ch) {
            case KEY_MOUSE: {
                const vtkbd_mouse_t *m = vkey_get_mouse();
                if (!m || m->is_release)
                    break;
                if (m->is_motion) {
                    last_wheel_y = m->y;
                    wheel_is_touch = false;
                    break;
                }
                if (m->button == MOUSE_BTN_WHEEL_UP || m->button == MOUSE_BTN_WHEEL_DOWN) {
                    vs_locator_on_wheel(m->y, m->x);
                    int delta = (m->button == MOUSE_BTN_WHEEL_UP) ? -1 : 1;
                    int max_base = (count > rows && rows > 0) ? count - rows : 0;
                    int new_base = base + delta;
                    if (rows > 0 && new_base >= 0 && new_base <= max_base) {
                        base = new_base;
                        curr += delta;
                    } else if (count > 0) {
                        int key = psb_wheel_cursor_key(m, max_base == 0);
                        int cdelta = (key == KEY_UP) ? -1 : 1;
                        if (curr + cdelta >= 0 && curr + cdelta < count)
                            curr += cdelta;
                    }
                } else if (m->button == MOUSE_BTN_LEFT) {
                    vs_locator_reset_hover();
                    if (m->y >= 2 && m->y < 2 + vis) {
                        curr = base + (m->y - 2);
                        return items[curr].keys[0];
                    } else if (m->y == b_lines) {
                        int key = cmd_bar_find_key_at(m->y, m->x);
                        if (key) {
                            ch = key;
                            goto dispatch_key;
                        }
                    }
                } else if (m->button == MOUSE_BTN_RIGHT) {
                    vs_locator_reset_hover();
                    if (m->y >= 2 && m->y < 2 + vis)
                        curr = base + (m->y - 2);
                }
                break;
            }
            case KEY_UP:
            case Ctrl('P'):
                if (curr > 0)
                    curr--;
                break;
            case KEY_DOWN:
            case Ctrl('N'):
                if (curr + 1 < count)
                    curr++;
                break;
            case KEY_PGUP:
            case Ctrl('B'):
                curr = (curr >= rows) ? curr - rows : 0;
                break;
            case KEY_PGDN:
            case Ctrl('F'):
            case ' ':
                curr = (curr + rows < count) ? curr + rows : count - 1;
                break;
            case KEY_HOME:
                curr = 0;
                break;
            case KEY_END:
                curr = count - 1;
                break;
            case KEY_ENTER:
            case KEY_RIGHT:
                return items[curr].keys[0];
            case 'h':
            case 'H':
                // More input already queued means pasted text (e.g. an URL
                // starting with "http"), not a deliberate H for the angel.
                if (vkey_is_typeahead()) {
                    vkey_purge();
                    return 0;
                }
                return 'h';
            case I_OTHERDATA:
            case I_TIMEOUT:
                // Not a key press.
                break;
            case 'q':
            case 'Q':
            case KEY_LEFT:
            default:
                // Like the old help screens, any other key leaves.
                return 0;
        }
    }
}

static bool cmd_bar_has_item = true;

void
cmd_set_has_item(bool has_item) {
    cmd_bar_has_item = has_item;
}

static int
psb_help_item_cmp(const void *a, const void *b) {
    const psb_help_item_t *ia = (const psb_help_item_t *)a;
    const psb_help_item_t *ib = (const psb_help_item_t *)b;
    if (ia->cmd->prio != ib->cmd->prio)
        return ib->cmd->prio - ia->cmd->prio;
    return ia->order - ib->order;
}

int
cmd_show_help_layers(const char *caption, const cmd_layer_t *layers) {
    const cmd_layer_t *layer;
    const cmd_t *cmd;
    int seen_keys[256];
    int n_seen = 0;
    psb_help_item_t items[128];
    int count = 0;

    for (layer = layers; layer && layer->cmds; layer++) {
        for (cmd = layer->cmds; cmd->key || cmd->func; cmd++) {
            if (cmd->key == EOF || cmd->key == 0)
                continue;
            bool masked = psb_is_key_seen(seen_keys, n_seen, cmd->key);
            if (n_seen < (int)ARRAY_SIZE(seen_keys))
                seen_keys[n_seen++] = cmd->key;
            if (masked || !psb_check_perm(cmd->permission) ||
                (cmd->need_item && !cmd_bar_has_item))
                continue;
            if (cmd->label || cmd->helpstr) {
                if (count < (int)ARRAY_SIZE(items)) {
                    items[count].cmd = cmd;
                    items[count].keys[0] = cmd->key;
                    items[count].n_keys = 1;
                    items[count].order = count;
                    count++;
                }
            } else if (cmd->func) {
                for (int i = count - 1; i >= 0; i--) {
                    if (items[i].cmd->func == cmd->func) {
                        if (items[i].n_keys < 16)
                            items[i].keys[items[i].n_keys++] = cmd->key;
                        break;
                    }
                }
            } else if (count > 0) {
                if (items[count - 1].n_keys < 16)
                    items[count - 1].keys[items[count - 1].n_keys++] = cmd->key;
            }
        }
    }
    if (count <= 0)
        return 0;

    qsort(items, count, sizeof(psb_help_item_t), psb_help_item_cmp);

    cmd_bar_hotspot_state_t saved_state = {0};
    bool has_saved_state = false;
    if (hs_state) {
        saved_state = *hs_state;
        has_saved_state = true;
    }

    int ret = cmd_show_help_layers_inner(caption, items, count);

    if (has_saved_state && hs_state)
        *hs_state = saved_state;
    return ret;
}

typedef struct {
    const cmd_t *cmd;
    int prio;
    int order;
} cmd_cand_t;

static int
cmd_cand_cmp(const void *a, const void *b) {
    const cmd_cand_t *ca = (const cmd_cand_t *)a;
    const cmd_cand_t *cb = (const cmd_cand_t *)b;
    if (ca->prio != cb->prio)
        return cb->prio - ca->prio;
    return ca->order - cb->order;
}


static const cmd_bar_hotspot_t *
cmd_bar_find_hotspot(int y, int x, const cmd_layer_t *layers) {
    if (!hs_state)
        return NULL;
    bool layer_match = false;
    int n_cmd_layers = hs_state->n_layer_cmds;
    if (n_cmd_layers > PSB_MAX_CMD_LAYERS) n_cmd_layers = PSB_MAX_CMD_LAYERS;
    for (const cmd_layer_t *l = layers; l && l->cmds; l++) {
        if (l->cmds == bbs_global_cmds)
            continue;
        for (int i = 0; i < n_cmd_layers; i++) {
            if (l->cmds == hs_state->layer_cmds[i]) {
                layer_match = true;
                break;
            }

        }
        if (layer_match)
            break;
    }
    int n = hs_state->n_items;
    if (n > MAX_CMD_BAR_HOTSPOTS) n = MAX_CMD_BAR_HOTSPOTS;
    for (int i = 0; i < n; i++) {
        const cmd_bar_hotspot_t *hs = &hs_state->items[i];
        if (hs->y == y && x >= hs->x_start && x < hs->x_end) {
            if (hs->cmd == NULL) {
                if (layer_match)
                    return hs;
                continue;
            }
            for (const cmd_layer_t *l = layers; l && l->cmds; l++) {
                for (const cmd_t *c = l->cmds; c->key || c->func; c++) {
                    if (c == hs->cmd)
                        return hs;
                }
            }
        }
    }
    return NULL;
}

int
cmd_bar_find_hotspot_key(int y, int x, const cmd_layer_t *layers) {
    const cmd_bar_hotspot_t *hs = cmd_bar_find_hotspot(y, x, layers);
    return hs ? hs->key : 0;
}

// The keys to show in the bar for cmd, from a layer (so the cmds after it
// end with the terminator), if it starts a run of digit keys to the same
// function, as "1-9" or "0-9"; or NULL to show its own key.
static const char *
cmd_bar_digit_range(const cmd_t *cmd)
{
    if (cmd->key != '0' && cmd->key != '1')
        return NULL;
    // Stops at the terminator (key 0) before reading past it.
    for (int i = 1; cmd->key + i <= '9'; i++) {
        if (cmd[i].key != cmd->key + i || cmd[i].func != cmd->func)
            return NULL;
    }
    return cmd->key == '0' ? "0-9" : "1-9";
}

static bool
cmd_bar_place(int r, int row_bit, const cmd_t *cmd,
              const cmd_t *row_cmds[][64], int *row_cmd_count, int *avail_cols, bool is_inline) {
    const char *keys = cmd_bar_digit_range(cmd);
    int w = is_inline ? ((row_cmd_count[r] == 0 ? 1 : 0) + cmd_bar_cmd_raw_width(cmd, keys))
                      : cmd_bar_cmd_width(cmd, row_bit, keys);
    if (w > avail_cols[r] || row_cmd_count[r] >= 64)
        return false;
    row_cmds[r][row_cmd_count[r]++] = cmd;
    avail_cols[r] -= w;
    return true;
}

void
vs_cmd_bar(int row_type, const char *prompt, const cmd_layer_t *cmd_layers) {
    static const int all_row_bits[] = {
        VS_HEADER, VS_SUB_HEADER, VS_COL_HEADER,
        VS_DATA, VS_SUB_FOOTER, VS_FOOTER
    };
    int active_rows[VS_ROW_COUNT];
    int n_rows = 0;
    for (int i = 0; i < VS_ROW_COUNT; i++) {
        if (row_type & all_row_bits[i])
            active_rows[n_rows++] = all_row_bits[i];
    }
    if (n_rows == 0)
        return;

    const char *sub_prompt = "";
    const char *footer_caption = NULL;

    if (prompt) {
        if (row_type & VS_FOOTER)
            footer_caption = prompt;
        else
            sub_prompt = prompt;
    }

    bool is_inline = (n_rows == 1 && active_rows[0] == VS_FOOTER &&
                      (!footer_caption || !*footer_caption));

    int seen_keys[256];
    int n_seen = 0;
    cmd_cand_t cands[64];
    int n_cands = 0;
    const cmd_layer_t *layer;
    const cmd_t *cmd;

    if (hs_state) {
        hs_state->n_layer_cmds = 0;
        for (layer = cmd_layers; layer && layer->cmds; layer++) {
            if (hs_state->n_layer_cmds < PSB_MAX_CMD_LAYERS)
                hs_state->layer_cmds[hs_state->n_layer_cmds++] = layer->cmds;
        }
    }
    const cmd_t *usage_cmd = NULL;
    const cmd_t *quit_cmd = NULL;
    for (layer = cmd_layers; layer && layer->cmds; layer++) {
        for (cmd = layer->cmds; cmd->key || cmd->func; cmd++) {
            if (cmd->key == EOF || cmd->key == 0)
                continue;
            if (cmd->prio == CMD_PRIO_USAGE && cmd->label && !usage_cmd) {
                if (psb_check_perm(cmd->permission) &&
                    (!cmd->need_item || cmd_bar_has_item))
                    usage_cmd = cmd;
            }
            if (cmd->prio == CMD_PRIO_QUIT && cmd->label && !quit_cmd) {
                if (psb_check_perm(cmd->permission) &&
                    (!cmd->need_item || cmd_bar_has_item))
                    quit_cmd = cmd;
            }
            if (cmd->key == 'h' && cmd->label && !usage_cmd) {
                if (psb_check_perm(cmd->permission) &&
                    (!cmd->need_item || cmd_bar_has_item))
                    usage_cmd = cmd;
            }
            if (cmd->key == KEY_LEFT && cmd->label && !quit_cmd) {
                if (psb_check_perm(cmd->permission) &&
                    (!cmd->need_item || cmd_bar_has_item))
                    quit_cmd = cmd;
            }
            bool masked = psb_is_key_seen(seen_keys, n_seen, cmd->key);
            if (n_seen < (int)ARRAY_SIZE(seen_keys))
                seen_keys[n_seen++] = cmd->key;
            if (masked || !psb_check_perm(cmd->permission) ||
                (cmd->need_item && !cmd_bar_has_item))
                continue;
            if (cmd->prio == CMD_PRIO_QUIT || cmd->prio == CMD_PRIO_USAGE ||
                cmd->key == 'h' || cmd->key == KEY_LEFT)
                continue;
            if (cmd->label && cmd->prio > CMD_PRIO_NONE && n_cands < (int)ARRAY_SIZE(cands)) {
                cands[n_cands].cmd = cmd;
                cands[n_cands].prio = cmd->prio;
                cands[n_cands].order = n_cands;
                n_cands++;
            }
        }
    }

    for (int r = 0; r < n_rows; r++)
        cmd_bar_clear_row_hotspots(vs_row_line(active_rows[r]));

    qsort(cands, n_cands, sizeof(cmd_cand_t), cmd_cand_cmp);

    int footer_r = -1;
    for (int r = 0; r < n_rows; r++) {
        if (active_rows[r] == VS_FOOTER) {
            footer_r = r;
            break;
        }
    }

    const cmd_t *right_cmds[2];
    int n_right_cmds = 0;
    int right_tail_width = 0;

    if (footer_r >= 0) {
        int prefix_w = is_inline ? vgetx() : (footer_caption ? vs_footer_caption_width(footer_caption) : 0);
        int usage_w = usage_cmd ? (is_inline ? cmd_bar_cmd_raw_width(usage_cmd, NULL)
                                             : cmd_bar_cmd_width(usage_cmd, VS_FOOTER, NULL))
                                : 0;
        int quit_w = quit_cmd ? (is_inline ? cmd_bar_cmd_raw_width(quit_cmd, NULL)
                                           : cmd_bar_cmd_width(quit_cmd, VS_FOOTER, NULL))
                              : 0;

        bool show_quit = false;
        if (quit_cmd && (prefix_w + quit_w <= SAFE_MAX_COL))
            show_quit = true;

        if (show_quit) {
            right_cmds[n_right_cmds++] = quit_cmd;
            right_tail_width += quit_w;
        }
        if (usage_cmd && (prefix_w + right_tail_width + usage_w <= SAFE_MAX_COL || n_right_cmds == 0)) {
            right_cmds[n_right_cmds++] = usage_cmd;
            right_tail_width += usage_w;
        }
    }

    const cmd_t *row_cmds[VS_ROW_COUNT][64];
    int row_cmd_count[VS_ROW_COUNT] = {0};
    int avail_cols[VS_ROW_COUNT];

    for (int r = 0; r < n_rows; r++) {
        if (active_rows[r] == VS_FOOTER) {
            int prefix_w = is_inline ? vgetx() : (footer_caption ? vs_footer_caption_width(footer_caption) : 0);
            avail_cols[r] = SAFE_MAX_COL - prefix_w - right_tail_width;
        } else {
            const char *p = (r == 0) ? sub_prompt : "";
            avail_cols[r] = (t_columns - 1) - stream_width(p);
        }
        if (avail_cols[r] < 0)
            avail_cols[r] = 0;
    }

    bool placed[ARRAY_SIZE(cands)] = {false};

    if (n_rows > 1) {
        for (int i = 0; i < n_cands; i++) {
            if (!placed[i] && cands[i].prio <= CMD_PRIO_NORM) {
                if (cmd_bar_place(0, active_rows[0], cands[i].cmd, row_cmds, row_cmd_count, avail_cols, is_inline))
                    placed[i] = true;
            }
        }
        int bottom_r = n_rows - 1;
        for (int i = 0; i < n_cands; i++) {
            if (!placed[i] && cands[i].prio >= CMD_PRIO_HIGH) {
                if (cmd_bar_place(bottom_r, active_rows[bottom_r], cands[i].cmd, row_cmds, row_cmd_count, avail_cols, is_inline))
                    placed[i] = true;
            }
        }
        for (int i = 0; i < n_cands; i++) {
            if (placed[i]) continue;
            for (int r = 0; r < n_rows; r++) {
                if (cmd_bar_place(r, active_rows[r], cands[i].cmd, row_cmds, row_cmd_count, avail_cols, is_inline)) {
                    placed[i] = true;
                    break;
                }
            }
        }
    } else if (active_rows[0] == VS_SUB_HEADER) {
        for (int i = 0; i < n_cands; i++) {
            if (!placed[i] && cands[i].prio <= CMD_PRIO_NORM) {
                if (cmd_bar_place(0, active_rows[0], cands[i].cmd, row_cmds, row_cmd_count, avail_cols, is_inline))
                    placed[i] = true;
            }
        }
    } else {
        for (int i = 0; i < n_cands; i++) {
            if (!placed[i]) {
                if (cmd_bar_place(0, active_rows[0], cands[i].cmd, row_cmds, row_cmd_count, avail_cols, is_inline))
                    placed[i] = true;
            }
        }
    }

    for (int r = 0; r < n_rows; r++) {
        if (active_rows[r] == VS_FOOTER) {
            if (!is_inline) {
                move(b_lines, 0);
                clrtoeol();
                if (footer_caption && *footer_caption)
                    vs_footer_draw_caption(footer_caption);
            }
            outs(VCLR_FOOTER);

            for (int i = 0; i < row_cmd_count[r]; i++) {
                bool need_sp = is_inline ? (i == 0) : true;
                cmd_bar_draw_cmd_ex(b_lines, VS_FOOTER, row_cmds[r][i],
                                    cmd_bar_digit_range(row_cmds[r][i]), need_sp);
            }

            if (n_right_cmds > 0) {
                int target_x = SAFE_MAX_COL - right_tail_width;
                int cur_x = vgetx();
                if (target_x > cur_x)
                    nblank(target_x - cur_x);

                for (int i = 0; i < n_right_cmds; i++) {
                    bool need_sp = is_inline ? false : true;
                    cmd_bar_draw_cmd_ex(b_lines, VS_FOOTER, right_cmds[i], NULL, need_sp);
                }
            }

            int cur_x = vgetx();
            if (cur_x < SAFE_MAX_COL)
                nblank(SAFE_MAX_COL - cur_x);
            outc(' ');
            outs(ANSI_RESET);
        } else {
            int line = vs_row_line(active_rows[r]);
            if (line >= 0) {
                move(line, 0);
                clrtoeol();
                if (r == 0 && sub_prompt[0])
                    outs(sub_prompt);

                for (int i = 0; i < row_cmd_count[r]; i++) {
                    bool need_sp = (i > 0 || (r == 0 && sub_prompt[0] && sub_prompt[strlen(sub_prompt) - 1] != ' '));
                    cmd_bar_draw_cmd_ex(line, active_rows[r], row_cmds[r][i],
                                        cmd_bar_digit_range(row_cmds[r][i]), need_sp);
                }
            }
        }
    }
}

void
cmd_render_footer_layers(const char *caption, const cmd_layer_t *layers) {
    vs_cmd_bar(VS_FOOTER, caption ? caption : "頁面瀏覽", layers);
}

static void
cmd_set_curr(cmd_ctx_t *ctx, int new_curr) {
    if (ctx->curr == new_curr)
        return;
    if (ctx->on_select)
        ctx->on_select(ctx, new_curr);
    ctx->curr = new_curr;
}

static int
cmd_dispatch_single_layer(const cmd_layer_t *layer, cmd_ctx_t *ctx,
                          void *default_priv, const cmd_t *target_cmd) {
    const cmd_t *cmd;
    ctx->priv = layer->priv ? layer->priv : default_priv;

    for (cmd = layer->cmds; cmd->key || cmd->func; cmd++) {
        if (target_cmd) {
            if (cmd != target_cmd)
                continue;
        } else {
            if (cmd->key != ctx->key)
                continue;
        }
        if (!cmd->func || !psb_check_perm(cmd->permission) ||
            (cmd->need_item && ctx->total <= 0))
            continue;
        if ((cmd->permission & PERM_BM) && !PERM_IS_CAN(cmd->permission) &&
            !moderator_mode_holds())
            return 0;
        int ret = cmd->func(ctx);
        if (ret == PSB_NA)
            continue;
        if (ret == REDRAW_FOOTER)
            ctx->redraw_footer_lines = 1;
        return 0;
    }
    return PSB_NA;
}

int
cmd_dispatch_layers(const cmd_layer_t *layers, cmd_ctx_t *ctx,
                    const char *caption) {
    const cmd_layer_t *layer;
    void *default_priv = ctx->priv;
    bool redispatched = false;
    const cmd_t *target_cmd = NULL;
    bool is_item_click_enter = false;
    ctx->active_layers = layers;
    ctx->caption = caption;
    cmd_set_has_item(ctx->total > 0);

    vs_locator_set_bounds(-1, -1);

    if (ctx->key != KEY_MOUSE) {
        vs_locator_reset_hover();
    } else {
        const vtkbd_mouse_t *m = vkey_get_mouse();
        if (!m)
            return PSB_NA;

        int list_top = (ctx->header_lines > 0) ? ctx->header_lines : vs_row_line(VS_DATA);
        int vis = ctx->visible_rows;
        if (vis <= 0) {
            vis = ctx->total - ctx->base;
            if (ctx->rows > 0 && vis > ctx->rows)
                vis = ctx->rows;
        }
        if (vis < 0)
            vis = 0;
        bool in_list = (m->y >= list_top && m->y < list_top + vis);

        if (m->is_motion) {
            last_wheel_y = m->y;
            wheel_is_touch = false;
            if (in_list)
                vs_locator_set(m->y);
            else
                vs_locator_clear();
            return 0;
        }
        if (m->is_release)
            return 0;

        if (m->button == MOUSE_BTN_WHEEL_UP || m->button == MOUSE_BTN_WHEEL_DOWN) {
            vs_locator_on_wheel(m->y, m->x);
            int delta = (m->button == MOUSE_BTN_WHEEL_UP) ? -1 : 1;
            int max_base = (ctx->total > ctx->rows && ctx->rows > 0)
                           ? ctx->total - ctx->rows : 0;
            int new_base = ctx->base + delta;
            if (ctx->rows > 0 && new_base >= 0 && new_base <= max_base) {
                ctx->base = new_base;
                ctx->curr += delta;
                int max_curr = (ctx->base + ctx->rows - 1 < ctx->total - 1)
                               ? ctx->base + ctx->rows - 1
                               : ctx->total - 1;
                ctx->curr = clamp_int(ctx->curr, ctx->base, max_curr > 0 ? max_curr : 0);
                return 0;
            }
            ctx->key = psb_wheel_cursor_key(m, max_base == 0);
        } else if (m->button == MOUSE_BTN_LEFT) {
            vs_locator_reset_hover();
            const cmd_bar_hotspot_t *hs = cmd_bar_find_hotspot(m->y, m->x, layers);
            if (hs) {
                ctx->key = hs->key;
                target_cmd = hs->cmd;
            } else if (in_list) {
                int clicked_idx = ctx->base + (m->y - list_top);
                cmd_set_curr(ctx, clicked_idx);
                ctx->key = KEY_ENTER;
                is_item_click_enter = true;
            } else {
                return 0;
            }
        } else if (m->button == MOUSE_BTN_RIGHT) {
            vs_locator_reset_hover();
            if (in_list) {
                int clicked_idx = ctx->base + (m->y - list_top);
                cmd_set_curr(ctx, clicked_idx);
            }
            return 0;
        } else {
            return PSB_NA;
        }
    }

    cmd_bar_hotspot_state_t saved_state = {0};
    bool has_saved_state = false;
    if (hs_state) {
        saved_state = *hs_state;
        has_saved_state = true;
        cmd_bar_clear_hotspots();
    }

    while (1) {
        int ret = PSB_NA;
        ctx->redispatch = false;
        for (layer = layers; layer && layer->cmds; layer++) {
            ret = cmd_dispatch_single_layer(layer, ctx, default_priv, target_cmd);
            if (ret != PSB_NA)
                break;
        }
        if (ret == PSB_NA && is_item_click_enter && ctx->key == KEY_ENTER) {
            ctx->key = KEY_RIGHT;
            is_item_click_enter = false;
            continue;
        }
        if (ctx->redispatch && !redispatched) {
            redispatched = true;
            target_cmd = NULL;
            continue;
        }
        if (has_saved_state && hs_state)
            *hs_state = saved_state;
        ctx->priv = default_priv;
        return ret;
    }
}

int
cmd_footer_select(const char *caption, const cmd_layer_t *layers, cmd_ctx_t *ctx) {
    cmd_ctx_t local_ctx;
    if (!ctx) {
        memset(&local_ctx, 0, sizeof(local_ctx));
        ctx = &local_ctx;
    }
    cmd_set_has_item(ctx->total > 0);
    ctx->caption = caption;
    ctx->active_layers = layers;

    vs_cmd_bar(VS_FOOTER, caption, layers);

    vs_locator_set_bounds(0, 0);
    int ch = vkey();
    vs_locator_set_bounds(-1, -1);

    ctx->key = ch;

    const cmd_t *target_cmd = NULL;

    if (ch == KEY_MOUSE) {
        const vtkbd_mouse_t *m = vkey_get_mouse();
        if (!m || m->button != MOUSE_BTN_LEFT || m->is_release || m->is_motion) {
            vs_locator_reset_hover();
            return 0;
        }
        const cmd_bar_hotspot_t *hs = cmd_bar_find_hotspot(m->y, m->x, layers);
        if (!hs) {
            vs_locator_reset_hover();
            return 0;
        }
        ctx->key = hs->key;
        target_cmd = hs->cmd;
        if (!target_cmd && ctx->key) {
            for (const cmd_layer_t *l = layers; l && l->cmds; l++) {
                for (const cmd_t *c = l->cmds; c->key || c->func; c++) {
                    if (c->key == ctx->key) {
                        if (psb_check_perm(c->permission) && (!c->need_item || cmd_bar_has_item)) {
                            target_cmd = c;
                            break;
                        }
                    }
                }
                if (target_cmd)
                    break;
            }
        }
    } else {
        int ch_lower = (ch >= 'A' && ch <= 'Z') ? (ch - 'A' + 'a') : ch;
        for (const cmd_layer_t *l = layers; l && l->cmds; l++) {
            for (const cmd_t *c = l->cmds; c->key || c->func; c++) {
                int c_lower = (c->key >= 'A' && c->key <= 'Z') ? (c->key - 'A' + 'a') : c->key;
                if (c->key == ch || (c->key && c_lower == ch_lower)) {
                    if (psb_check_perm(c->permission) && (!c->need_item || cmd_bar_has_item)) {
                        target_cmd = c;
                        break;
                    }
                }
            }
            if (target_cmd)
                break;
        }
    }

    if (target_cmd) {
        if (target_cmd->func) {
            void *orig_priv = ctx->priv;
            for (const cmd_layer_t *l = layers; l && l->cmds; l++) {
                for (const cmd_t *c = l->cmds; c->key || c->func; c++) {
                    if (c == target_cmd) {
                        ctx->priv = l->priv ? l->priv : orig_priv;
                        break;
                    }
                }
            }
            int ret = target_cmd->func(ctx);
            ctx->priv = orig_priv;
            vs_locator_reset_hover();
            return ret;
        }
        vs_locator_reset_hover();
        return target_cmd->key;
    }

    vs_locator_reset_hover();
    if (ch == KEY_MOUSE && ctx->key)
        return ctx->key;
    return 0;
}

int
cmd_footer_select_cmd(const char *caption, const cmd_t *cmds, void *priv) {
    const cmd_layer_t layers[] = {
        { cmds, priv },
        { NULL, NULL }
    };
    return cmd_footer_select(caption, layers, NULL);
}

static void
psb_build_default_layers(PSB_CTX *psbctx, cmd_layer_t *buf, size_t max_layers) {
    size_t idx = 0;
    if (psbctx->layers) {
        bool has_base = false;
        const cmd_layer_t *l = psbctx->layers;
        while (l->cmds && idx + 1 < max_layers) {
            if (l->cmds == psb_base_cmds)
                has_base = true;
            buf[idx++] = *l++;
        }
        if (!has_base && idx + 1 < max_layers) {
            buf[idx].cmds = psb_base_cmds;
            buf[idx].priv = NULL;
            idx++;
        }
    } else {
        if (psbctx->cmds && idx + 1 < max_layers) {
            buf[idx].cmds = psbctx->cmds;
            buf[idx].priv = psbctx->cmd.priv;
            idx++;
        }
        if (idx + 1 < max_layers) {
            buf[idx].cmds = bbs_global_cmds;
            buf[idx].priv = NULL;
            idx++;
        }
        if (idx + 1 < max_layers) {
            buf[idx].cmds = psb_base_cmds;
            buf[idx].priv = NULL;
            idx++;
        }
    }
    buf[idx].cmds = NULL;
    buf[idx].priv = NULL;
}

static void
psb_init_defaults(PSB_CTX *psbctx) {
    // pre-setup
    assert(psbctx);
    if (!psbctx->header)
        psbctx->header = psb_default_header;
    if (!psbctx->footer && !psbctx->cmds && !psbctx->layers)
        psbctx->footer = psb_default_footer;
    if (!psbctx->renderer)
        psbctx->renderer = psb_default_renderer;
    if (!psbctx->cursor)
        psbctx->cursor = psb_default_cursor;
    if (!psbctx->cursor_clear)
        psbctx->cursor_clear = psb_default_cursor_clear;

    if (psbctx->wrap)
        psbctx->cmd.wrap = true;

    psbctx->cmd.reload = true;
    psbctx->cmd.redraw = true;
    psbctx->cmd.redraw_header_lines = 0;
    psbctx->cmd.redraw_footer_lines = 0;
    psbctx->cmd.quit = false;
    psbctx->cached_base = -1;

    if (psbctx->cmd.total < 0)
        psbctx->cmd.total = 0;
    if (psbctx->cmd.total > 0 && psbctx->cmd.curr >= psbctx->cmd.total)
        psbctx->cmd.curr = psbctx->cmd.total - 1;
    else if (psbctx->cmd.curr < 0)
        psbctx->cmd.curr = 0;
    assert(psbctx->header_lines > 0 &&
           psbctx->footer_lines);
}

///////////////////////////////////////////////////////////////////////////
// PSB Columned Output Framework (VCOL integration)

static void
psb_sync_cols(PSB_CTX *psbctx)
{
    int n = psbctx->cols;
    if (n <= 0) {
        for (n = 0; n < PSB_MAX_COLS && (psbctx->vcols[n].label ||
                                         psbctx->vcols[n].minw ||
                                         psbctx->vcols[n].maxw ||
                                         psbctx->vcols[n].pri); n++)
            ;
        psbctx->cols = n;
    }
    int avail = t_columns - psbctx->col_paddings;
    VCOLW *w = psbctx->widths ? psbctx->widths : psbctx->col_widths;
    vs_cols_layout_ex(psbctx->vcols, w, psbctx->cols, avail, psbctx->col_expand_mode);
    if (psbctx->widths && psbctx->widths != psbctx->col_widths) {
        for (int c = 0; c < psbctx->cols && c < PSB_MAX_COLS; c++)
            psbctx->col_widths[c] = psbctx->widths[c];
    }
    psbctx->cached_vcols = psbctx->vcols;
    psbctx->cached_cols = t_columns;
}

void
psb_render_header_columns(PSB_CTX *ctx, const char *right_str)
{
    if (!ctx || !ctx->vcols)
        return;

    if (ctx->col_widths[0] == 0 || ctx->vcols != ctx->cached_vcols || ctx->cached_cols != t_columns)
        psb_sync_cols(ctx);

    const VCOLW *widths = ctx->widths ? ctx->widths : ctx->col_widths;
    int right_w = (right_str && *right_str) ? stream_width(right_str) : 0;
    VCOLW hdr_widths[PSB_MAX_COLS];
    memcpy(hdr_widths, widths, sizeof(VCOLW) * (ctx->cols < PSB_MAX_COLS ? ctx->cols : PSB_MAX_COLS));
    if (right_w > 0 && ctx->cols > 0) {
        int last = (ctx->cols < PSB_MAX_COLS ? ctx->cols : PSB_MAX_COLS) - 1;
        if (hdr_widths[last] > right_w)
            hdr_widths[last] -= right_w;
    }

    clrtoeol();
    outs(ANSI_REVERSE);
    vs_cols_labels(ctx->vcols, hdr_widths, ctx->cols);

    int rem = t_columns - vgetx();
    if (rem > 0) {
        if (right_w > 0 && rem >= right_w) {
            while (rem > right_w) {
                outc(' ');
                rem--;
            }
            outs(right_str);
        } else {
            while (rem > 0) {
                outc(' ');
                rem--;
            }
        }
    }
    outs(ANSI_RESET);
}

void
render_columns_array(PSB_CTX *ctx, const char *const *data, int n)
{
    if (!ctx || !ctx->vcols)
        return;
    if (ctx->col_widths[0] == 0 || ctx->vcols != ctx->cached_vcols || ctx->cached_cols != t_columns)
        psb_sync_cols(ctx);
    const VCOLW *w = ctx->widths ? ctx->widths : ctx->col_widths;
    vs_cols_array(ctx->vcols, w, ctx->cols, data, n);
}

int
psb_col_x(PSB_CTX *ctx, int col)
{
    if (!ctx || !ctx->vcols || col < 0 || col >= ctx->cols ||
        col >= PSB_MAX_COLS)
        return -1;
    if (ctx->col_widths[0] == 0 || ctx->vcols != ctx->cached_vcols || ctx->cached_cols != t_columns)
        psb_sync_cols(ctx);
    const VCOLW *w = ctx->widths ? ctx->widths : ctx->col_widths;
    int x = 0;
    for (int c = 0; c < col; c++)
        x += w[c];
    return x;
}

void
render_columns_v(PSB_CTX *ctx, va_list ap)
{
    if (!ctx || !ctx->vcols)
        return;
    if (ctx->col_widths[0] == 0 || ctx->vcols != ctx->cached_vcols || ctx->cached_cols != t_columns)
        psb_sync_cols(ctx);
    const VCOLW *w = ctx->widths ? ctx->widths : ctx->col_widths;
    vs_cols_v(ctx->vcols, w, ctx->cols, ap);
}

void
render_columns(PSB_CTX *ctx, ...)
{
    va_list ap;
    va_start(ap, ctx);
    render_columns_v(ctx, ap);
    va_end(ap);
}

int
psb_file_loader(PSB_CTX *psbctx) {
    if (!psbctx->filename || !psbctx->item_size)
        return 0;
    if (psbctx->cmd.reload) {
        psbctx->cmd.total = get_num_records(psbctx->filename, psbctx->item_size);
        return 0;
    }
    if (psbctx->window_buf && psbctx->cmd.total > 0) {
        get_records(psbctx->filename, psbctx->window_buf,
                    psbctx->item_size, psbctx->cmd.base + 1, psbctx->cmd.rows);
    }
    return 0;
}

void
psb_sync_cache(PSB_CTX *psbctx) {
    int rows = psbctx->cmd.rows;
    bool force = psbctx->cmd.reload;

    if (force) {
        psbctx->cached_base = -1;
        psbctx->cmd.redraw = true;
        if (psbctx->loader)
            psbctx->loader(psbctx);
        psbctx->cmd.reload = false;
        rows = t_lines - psbctx->header_lines - psbctx->footer_lines;
        assert(rows > 0);
        psbctx->cmd.rows = rows;
    }
    if (psbctx->cmd.quit)
        return;

    if (psbctx->cmd.total <= 0) {
        psbctx->cmd.curr = 0;
        psbctx->cmd.base = 0;
    } else {
        if (psbctx->cmd.curr >= psbctx->cmd.total)
            psbctx->cmd.curr = psbctx->cmd.total - 1;
        if (psbctx->cmd.curr < 0)
            psbctx->cmd.curr = 0;
        if (psbctx->cmd.curr < psbctx->cmd.base || psbctx->cmd.curr >= psbctx->cmd.base + rows)
            psbctx->cmd.base = (psbctx->cmd.curr / rows) * rows;
    }

    if (psbctx->vcols) {
        if (force || psbctx->col_widths[0] == 0 || psbctx->vcols != psbctx->cached_vcols || t_columns != psbctx->cached_cols) {
            psb_sync_cols(psbctx);
        }
    }

    if (psbctx->col_measurer && psbctx->cols > 0) {
        if (force || t_columns != psbctx->cached_cols) {
            int sum_w = 0;
            for (int c = 0; c < psbctx->cols && c < PSB_MAX_COLS; c++) {
                int max_w = psbctx->col_measurer(-1, c, psbctx);
                for (int i = 0; i < psbctx->cmd.total; i++) {
                    int w = psbctx->col_measurer(i, c, psbctx);
                    if (w > max_w)
                        max_w = w;
                }
                psbctx->col_widths[c] = max_w;
                sum_w += max_w;
            }
            int avail = t_columns - psbctx->col_paddings;
            if (avail > 0 && sum_w > avail) {
                int last = (psbctx->cols < PSB_MAX_COLS ? psbctx->cols : PSB_MAX_COLS) - 1;
                int prev_w = sum_w - psbctx->col_widths[last];
                if (avail - prev_w >= 8) {
                    psbctx->col_widths[last] = avail - prev_w;
                } else {
                    psbctx->col_widths[last] = 8;
                    if (last > 0 && avail > 8)
                        psbctx->col_widths[0] = avail - 8;
                }
            }
        }
    }

    if (psbctx->cmd.base != psbctx->cached_base ||
        rows != psbctx->cached_rows ||
        t_columns != psbctx->cached_cols) {
        if (psbctx->loader &&
            (psbctx->cmd.base != psbctx->cached_base || rows != psbctx->cached_rows ||
             t_columns != psbctx->cached_cols))
            psbctx->loader(psbctx);
        if (psbctx->cmd.quit)
            return;
        if (psbctx->cmd.total <= 0) {
            psbctx->cmd.curr = 0;
            psbctx->cmd.base = 0;
        } else {
            if (psbctx->cmd.curr >= psbctx->cmd.total)
                psbctx->cmd.curr = psbctx->cmd.total - 1;
            if (psbctx->cmd.curr < 0)
                psbctx->cmd.curr = 0;
            if (psbctx->cmd.curr < psbctx->cmd.base || psbctx->cmd.curr >= psbctx->cmd.base + rows)
                psbctx->cmd.base = (psbctx->cmd.curr / rows) * rows;
        }
        psbctx->cached_base = psbctx->cmd.base;
        psbctx->cached_rows = rows;
        psbctx->cached_cols = t_columns;
        psbctx->cmd.redraw = true;
    }
}

static void GCC_UNUSED
psb_on_select(cmd_ctx_t *ctx, int new_curr) {
    PSB_CTX *psbctx = container_of(ctx, PSB_CTX, cmd);
    if (psbctx->cmd.total <= 0)
        return;
    int old_curr = psbctx->cmd.curr;
    psbctx->cmd.curr = new_curr;
    if (old_curr != new_curr) {
        int base = psbctx->cmd.base;
        int rows = psbctx->cmd.rows;
        if (old_curr >= base && old_curr < base + rows && old_curr < psbctx->cmd.total) {
            int y = psbctx->header_lines + (old_curr - base);
            if (psbctx->cursor_clear(y, psbctx)) {
                move(y, 0);
                clrtoeol();
                psbctx->renderer(old_curr, psbctx);
                if (psbctx->decorate)
                    psbctx->decorate(psbctx);
            }
        }
        if (new_curr >= base && new_curr < base + rows && new_curr < psbctx->cmd.total) {
            int y = psbctx->header_lines + (new_curr - base);
            psbctx->cursor(y, psbctx);
        }
        refresh();
    }
}
int
psb_main(PSB_CTX *psbctx)
{
    cmd_layer_t active_layers[PSB_MAX_CMD_LAYERS];
    int old_curr = -1;

    psb_init_defaults(psbctx);

    while (!psbctx->cmd.quit) {
        int i;
        int rows = t_lines - psbctx->header_lines - psbctx->footer_lines;
        int base;

        assert(rows > 0);
        psbctx->cmd.rows = rows;
        psb_sync_cache(psbctx);
        if (psbctx->cmd.quit)
            break;
        rows = psbctx->cmd.rows;
        psb_build_default_layers(psbctx, active_layers, PSB_MAX_CMD_LAYERS);
        cmd_set_has_item(psbctx->cmd.total > 0);

        base = psbctx->cmd.base;
        bool full = psbctx->cmd.redraw;
        bool draw_header = full || (psbctx->cmd.redraw_header_lines > 0) ||
                           (psbctx->cmd.redraw_footer_lines > t_lines - psbctx->header_lines);
        bool draw_footer = full || (psbctx->cmd.redraw_footer_lines > 0) ||
                           (psbctx->cmd.redraw_header_lines > t_lines - psbctx->footer_lines);
        int top_dirty = psbctx->cmd.redraw_header_lines - psbctx->header_lines;
        int bot_dirty = psbctx->cmd.redraw_footer_lines - psbctx->footer_lines;

        if (full)
            clear();

        if (draw_header) {
            move(0, 0);
            if (!full)
                clrtoln(psbctx->header_lines);
            psbctx->col_header_right[0] = 0;
            if (psbctx->header)
                psbctx->header(psbctx);
            if (psbctx->vcols && !psbctx->custom_header_columns && psbctx->header_lines > 0) {
                move(psbctx->header_lines - 1, 0);
                psb_render_header_columns(psbctx, psbctx->col_header_right);
            }
        }

        if (psbctx->cmd.total == 0) {
            move(psbctx->header_lines, 0);
            if (!full)
                clrtoln(psbctx->header_lines + rows);
            if (psbctx->empty_renderer) {
                psbctx->empty_renderer(psbctx);
            }
        } else {
            int max_i = psbctx->cmd.total - base;
            if (max_i > rows)
                max_i = rows;
            for (i = 0; i < max_i; i++) {
                bool dirty_row = full ||
                                 (i < top_dirty) ||
                                 (i >= rows - bot_dirty) ||
                                 (old_curr != psbctx->cmd.curr &&
                                  (base + i == old_curr || base + i == psbctx->cmd.curr));
                if (!dirty_row)
                    continue;
                if (!full && old_curr != psbctx->cmd.curr && base + i == old_curr)
                    psbctx->cursor_clear(psbctx->header_lines + i, psbctx);
                move(psbctx->header_lines + i, 0);
                if (!full)
                    clrtoeol();
                psbctx->renderer(base + i, psbctx);
            }
            if (!full && max_i < rows) {
                move(psbctx->header_lines + max_i, 0);
                clrtoln(psbctx->header_lines + rows);
            }
            if (psbctx->decorate)
                psbctx->decorate(psbctx);
        }

        if (draw_footer) {
            move(t_lines - psbctx->footer_lines, 0);
            if (!full)
                clrtobot();
            if (psbctx->footer)
                psbctx->footer(psbctx);
            else
                cmd_render_footer_layers(psbctx->cmd.caption, active_layers);

            if (psbctx->allow_pbs_version_message) {
                prints(ANSI_COLOR(0;1;30) "%*s" ANSI_RESET, t_columns-2,
                       "-- Powered by P&S Browser System");
            }
        }
        psbctx->cmd.redraw = false;
        psbctx->cmd.redraw_header_lines = 0;
        psbctx->cmd.redraw_footer_lines = 0;

        old_curr = psbctx->cmd.curr;
        if (psbctx->cmd.total > 0) {
            i = psbctx->header_lines + psbctx->cmd.curr - base;
            move(i, 0);
            psbctx->cursor(i, psbctx);
        } else {
            move(b_lines, t_columns - 1);
        }
        int old_newmail = ISNEWMAIL(currutmp);
        int vis = psbctx->cmd.total - base;
        if (vis > rows) vis = rows;
        if (vis < 0) vis = 0;
        psbctx->cmd.header_lines = psbctx->header_lines;
        psbctx->cmd.visible_rows = vis;
        psbctx->cmd.on_select = psb_on_select;
        vs_locator_set_bounds(psbctx->header_lines, psbctx->header_lines + vis);
        psbctx->cmd.key = vkey();
        vs_locator_set_bounds(-1, -1);
        if (psbctx->cmd.key == EOF) {
            psbctx->cmd.quit = true;
            break;
        }

        int ret = PSB_NA;
        if (psbctx->on_key) {
            ret = psbctx->on_key(psbctx);
            if (ret == REDRAW_FOOTER)
                psbctx->cmd.redraw_footer_lines = 1;
        }
        if (ret == PSB_NA) {
            ret = cmd_dispatch_layers(active_layers, &psbctx->cmd, psbctx->cmd.caption);
        }

        if (ISNEWMAIL(currutmp) != old_newmail && !psbctx->cmd.redraw && !psbctx->cmd.reload) {
            psbctx->cmd.redraw = true;
        }
        if (ZA_Waiting()) {
            psbctx->cmd.quit = true;
        }
    }
    cmd_bar_clear_hotspots();
    return 0;
}

///////////////////////////////////////////////////////////////////////////
// Time Capsule: Edit History

#ifndef PVEH_LIMIT_NUMBER
#define PVEH_LIMIT_NUMBER   (199)
#endif

// The versions the time capsule keeps of the post fh of a board.
static int
tc_revisions(const char *community, const char *dir, const fileheader_t *fh)
{
    bof_post_ref_t ref = {
        .community = community, .bbs_dir = dir, .bbs_header = BOF_POST(fh),
    };
    int n = 0;

    return bof_get_post_revisions(&ref, &n) == BOF_OK ? n : 0;
}

// The file of version rev (0: the current one) of fh in dir, as above.
static void
tc_revision_file(const char *community, const char *dir,
                 const fileheader_t *fh, int rev, char *fname, size_t sz)
{
    char path[PATHLEN];
    bof_post_ref_t ref = {
        .community = community, .bbs_dir = dir, .bbs_header = BOF_POST(fh),
    };

    if ((rev ? bof_get_post_revision_file(&ref, rev, fname, sz) :
               bof_bbs_get_post_file(&ref, fname, sz)) == BOF_OK)
        return;
    // Not there (e.g. an expired revision): by its name, so it shows as
    // expired.
    setdirpath(path, dir, fh->filename);
    if (!rev)
        strlcpy(fname, path, sz);
    else if (!timecapsule_get_by_revision(path, rev, fname, sz))
        snprintf(fname, sz, "%s", "/dev/null");
}

typedef struct {
    const char *subject;
    const char *community;
    const char *dir;
    const fileheader_t *fh;
    int leave_for_recycle_bin;
    int rev_base;
    int base_as_current;
    time4_t *timestamps;
    // What bof knows of the versions of a post (from rev_base on): when
    // and by whom, so the list needs not fetch each version.
    bof_bbs_post_revision_t *revs;
    int nrevs;
} pveh_ctx;

static int
pveh_header(PSB_CTX *ctx) {
    pveh_ctx *cx = (pveh_ctx*) ctx->cmd.priv;
    vs_draw_hdr2(TIME_CAPSULE_NAME ": 編輯歷史", cx->subject);
    move(1, 0);
    outs("請注意本系統不會永久保留所有的編輯歷史。");
    outs("\n");
    return 0;
}

static void
pveh_solve_rev_filename(int rev, int i, char *fname, size_t sz_fname,
                        pveh_ctx *cx) {
    if (cx->base_as_current && i == 0)
        tc_revision_file(cx->community, cx->dir, cx->fh, 0, fname, sz_fname);
    else
        tc_revision_file(cx->community, cx->dir, cx->fh, rev + cx->rev_base,
                         fname, sz_fname);
}

static int
pveh_renderer(int i, PSB_CTX *ctx) {
    const char *subject = "";
    char fname[PATHLEN];
    time4_t ftime = 0;
    const time4_t INVALID_TS = -1;
    pveh_ctx *cx = (pveh_ctx*) ctx->cmd.priv;
    int curr = ctx->cmd.curr, total = ctx->cmd.total;
    int rev = total - i; // i/curr = 0 based, rev = 1 based
    const bof_bbs_post_revision_t *r = NULL;

    if (!(cx->base_as_current && i == 0) && cx->revs &&
        rev - 1 >= 0 && rev - 1 < cx->nrevs)
        r = &cx->revs[rev - 1];
    if (cx->timestamps[i] == 0 && r && r->edited_at) {
        cx->timestamps[i] = r->edited_at;
    }
    if (cx->timestamps[i] == 0) {
        pveh_solve_rev_filename(rev, i, fname, sizeof(fname), cx);
        ftime = dasht4(fname);
        // dasht returns 0 (same as 'never read' here) so we have to give ftime
        // a special value so it won't re-read next time.
        if (!ftime)
            ftime = INVALID_TS;
        cx->timestamps[i] = ftime;
    } else {
        ftime = cx->timestamps[i];
    }

    // ftime=-1 means 'invalid, but we've checked'. Check explicitly so we don't
    // need to worry if time4_is_valid considered -1 as ok or not.
    bool ts_is_valid = time4_is_valid(ftime) && (ftime != INVALID_TS);
    if (ts_is_valid)
        subject = Cdate4(&ftime);
    else
        subject = "(記錄已過保留期限/已清除)";

    prints("   %s%s  版本: ",
           (i == curr) ? ANSI_COLOR(1;41;37) : "",
           ts_is_valid ? "" : ANSI_COLOR(1;30));
    if (cx->base_as_current && i == 0)
        outs("[目前版本]");
    else
        prints("#%09d", rev + cx->rev_base);
    if (r && r->editor[0]) {
        prints("  修改者: %-12s", r->editor);
        prints("  時間: %-*s" ANSI_RESET, t_columns - 53, subject);
    } else
        prints("  時間: %-*s" ANSI_RESET, t_columns - 31, subject);
    return 0;
}

static int
pveh_cmd_view(cmd_ctx_t *ctx) {
    char fname[PATHLEN];
    pveh_ctx *cx = (pveh_ctx *)ctx->priv;
    int rev = ctx->total - ctx->curr;
    pveh_solve_rev_filename(rev, ctx->curr, fname, sizeof(fname), cx);
    more(fname, YEA);
    ctx->redraw = true;
    return 0;
}

static int
pveh_cmd_recycle_bin(cmd_ctx_t *ctx) {
    pveh_ctx *cx = (pveh_ctx *)ctx->priv;
    cx->leave_for_recycle_bin = 1;
    ctx->quit = true;
                return 0;
}

static int
pveh_cmd_mail(cmd_ctx_t *ctx) {
    char fname[PATHLEN];
    char ans[3];
    pveh_ctx *cx = (pveh_ctx *)ctx->priv;
    int rev = ctx->total - ctx->curr;
    pveh_solve_rev_filename(rev, ctx->curr, fname, sizeof(fname), cx);
    getdata(b_lines-2, 0, "確定要把此份文件回存至信箱嗎? [y/N]: ",
            ans, sizeof(ans), LCECHO);
    if (*ans == 'y') {
        if (mail_send_file(cuser.userid, cx->subject,
                           fname, RECYCLE_BIN_OWNER) == 0) {
            vmsg("儲存完成，請至信箱檢查備忘錄信件");
        } else
            vmsg("儲存失敗，請至 " BN_BUGREPORT " 看板報告，謝謝");
    }
    ctx->redraw_footer_lines = 3;
    return 0;
}

static const cmd_t pveh_cmds[] = {
    { KEY_ENTER, "選擇", "檢視此版本的歷史內容", pveh_cmd_view, 0, CMD_PRIO_MAX, true },
    { KEY_RIGHT, NULL, NULL, pveh_cmd_view, 0, CMD_PRIO_NONE, true },
    { 'r', NULL, NULL, pveh_cmd_view, 0, CMD_PRIO_NONE, true },
    { 'x', "存入信箱", "將此份歷史文件回存至個人信箱", pveh_cmd_mail, 0, CMD_PRIO_HIGH, true },
    { 'X', NULL, NULL, pveh_cmd_mail, 0, CMD_PRIO_NONE, true },
    { '~', RECYCLE_BIN_NAME, "切換至資源回收筒", pveh_cmd_recycle_bin, 0, CMD_PRIO_HIGH },
    { 0, NULL, NULL, NULL, 0, CMD_PRIO_NONE }
};

static int
pveh_welcome() {
    // warning screen!
    static char is_first_enter_pveh = 1;

    if (is_first_enter_pveh) {
        is_first_enter_pveh = 0;
        clear();
        move(2, 0);
        outs(ANSI_COLOR(1;31)
"  歡迎使用 Time Capsule 的編輯歷史瀏覽系統!\n\n" ANSI_RESET
"  提醒您: (1) 所有的資料僅供參考，站方不保證此處為完整的電磁記錄。\n\n"
"          (2) 所有的資料都可能不定期由系統清除掉。\n"
"              無編輯歷史不能代表沒有編輯過，也可能是被清除了\n\n"
"   Mini FAQ:\n\n"
"   Q: 怎樣才會有歷史記錄 (增加版本數)?\n"
"   A: 在系統更新後每次使用 E 編輯文章並存檔就會有記錄。" COMMENT_STR "不會增加記錄版本數\n\n"
"   Q: 通常歷史會保留多久?\n"
"   A: 看板約3~4週，信箱約2~3週\n\n"
"   Q: 檔案被刪了也可以看歷史嗎?\n"
"   A: 屍體還在看板上可以直接對<本文已被刪除>按，不然就先進"
       RECYCLE_BIN_NAME "(~)再找\n"
            );
        doupdate();
        pressanykey();
    }
    return 0;
}


int
psb_view_edit_history(const char *community, const char *dir,
                      const fileheader_t *fh, int maxrev,
                      int current_as_base) {
    pveh_ctx pvehctx = {
        .subject = fh->title,
        .community = community,
        .dir = dir,
        .fh = fh,
        .rev_base = 0,
        .base_as_current = current_as_base,
    };
    PSB_CTX ctx = {
        .cmd = {
            .curr = 0,
            .total = maxrev + pvehctx.base_as_current,
            .priv = (void*)&pvehctx,
            .caption = "編輯歷史",
        },
        .header_lines = 3,
        .footer_lines = 2,
        .allow_pbs_version_message = 1,
        .header = pveh_header,
        .renderer = pveh_renderer,
        .cmds = pveh_cmds,
    };

    pveh_welcome();

    if (maxrev > PVEH_LIMIT_NUMBER) {
        pvehctx.rev_base = maxrev - PVEH_LIMIT_NUMBER;
        ctx.cmd.total -= pvehctx.rev_base;
    }

    pvehctx.timestamps = (time4_t*) malloc (sizeof(time4_t) * ctx.cmd.total);
    if (!pvehctx.timestamps) {
        vmsgf("內部錯誤，請至" BN_BUGREPORT "看板報告，謝謝");
        return 0;
    }
    // load on demand!
    memset(pvehctx.timestamps, 0, sizeof(time4_t) * ctx.cmd.total);

    // Of a post, what bof knows of its versions, all at once.
    if (maxrev > pvehctx.rev_base &&
        (pvehctx.revs = calloc(maxrev - pvehctx.rev_base,
                               sizeof(*pvehctx.revs)))) {
        bof_list_post_revisions_t req = {
            .post = {
                .community = community, .bbs_dir = dir, .bbs_header = BOF_POST(fh),
            },
            .start = pvehctx.rev_base, .limit = maxrev - pvehctx.rev_base,
        };
        bof_list_post_revisions_response_t res = {
            .revisions = pvehctx.revs,
        };
        if (bbs_list_post_revisions(&req, &res) == BOF_OK)
            pvehctx.nrevs = res.count;
    }

    psb_main(&ctx);
    free(pvehctx.revs);
    free(pvehctx.timestamps);
    return pvehctx.leave_for_recycle_bin;
}

///////////////////////////////////////////////////////////////////////////
// Time Capsule: Recycle Bin
#ifndef PVRB_LIMIT_NUMBER
#define PVRB_LIMIT_NUMBER   (103000/10)
#endif

typedef struct {
    const char *community;
    const char *dirbase;
    const char *subject;
    int viewbase;
    fileheader_t *records;
} pvrb_ctx;

// Kept const to stay in .rodata / .data.rel.ro and avoid dirtying .data RSS.
static const VCOL pvrb_coldefs[] = {
    {"", 1, 1, 100},
    {"  編號  ", 8, 8, 20},
    {"日 期", 6, 6, 30},
    {"作  者       ", 13, 13, 50},
    {"標      題", 20, TTLEN + 1, 100},
    {0},
};
#define PVRB_COLS (ARRAY_SIZE(pvrb_coldefs) - 1)

static int
pvrb_header(PSB_CTX *ctx) {
    pvrb_ctx *cx = (pvrb_ctx*) ctx->cmd.priv;
    vs_draw_hdr2(TIME_CAPSULE_NAME ": " RECYCLE_BIN_NAME, cx->subject);
    move(1, 0);
    outs("請注意此處的檔案將不定期清除。\n");
    psb_render_header_columns(ctx, NULL);
    return 0;
}

static int
pvrb_renderer(int i, PSB_CTX *ctx) {
    pvrb_ctx *cx = (pvrb_ctx*) ctx->cmd.priv;
    int total = ctx->cmd.total;
    fileheader_t *fh = &cx->records[total - i - 1];

    char num[32];
    SNPRINTF(num, "%06d", total - i);

    render_columns(ctx, "", num, fh->date, fh->owner, fh->title);
    return 0;
}

static int
pvrb_search(char key, int curr, int total, pvrb_ctx *cx) {
    fileheader_t *fh;
    static char search_str[FNSIZE] = "";
    static char search_cmd = 0;
    const char *prompt = "";
    const char *aid_str = NULL;
    aidu_t aidu = 0;
    int need_input = 1;

    if (key == 'n') {
        key = search_cmd;
        if (key) {
            need_input = 0;
            if (curr + 1 < total)
                curr ++;
        } else
            key = '/';
    }

    if (key == '#')
        prompt = "請輸入文章代碼: #";
    else if (key == '/')
        prompt = "請輸入標題關鍵字: ";
    else if (key == 'a')
        prompt = "請輸入作者關鍵字: ";
    else {
        assert(!"unknown search command");
        return PSB_NA;
    }

    assert(sizeof(search_str) >= FNSIZE);
    if (need_input &&
        getdata(b_lines-1, 0, prompt, search_str, FNSIZE, DOECHO) < 1)
        return PSB_NA;

    // cache for next cache.
    search_cmd = key;

    if (key == '#') {
        // AID search is very special, we have to search from begin to end.
        curr = 0;
        aid_str = search_str;
        while (*aid_str == ' ' || *aid_str == '#')
            aid_str++;
        aidu = aidc2aidu(aid_str);
        if (!aidu)
            return -2;
    }

    // the records was in reversed ordering
    for (; curr < total; curr++) {
        fh = &cx->records[total - curr - 1];
        if ((key == '/' && mbs_strcasestr(fh->title, search_str)) ||
            (key == 'a' && mbs_strcasestr(fh->owner, search_str)) ||
            (key == '#' && fn2aidu(fh->filename) == aidu)) {
            // found something. return as current index.
            return curr;
        }
    }
    return -2;
}

static int
pvrb_cmd_view(cmd_ctx_t *ctx) {
    int maxrev;
    pvrb_ctx *cx = (pvrb_ctx *)ctx->priv;
    fileheader_t *fh = &cx->records[ctx->total - ctx->curr - 1];
    const char *err_no_rev = "抱歉，本文歷史資料已被系統清除。";

    maxrev = tc_revisions(cx->community, cx->dirbase, fh);
    if (maxrev == 1) {
        char revfname[PATHLEN];
        tc_revision_file(cx->community, cx->dirbase, fh, 1, revfname,
                         sizeof(revfname));
        more(revfname, YEA);
        ctx->redraw = true;
    } else if (maxrev > 1) {
        psb_view_edit_history(cx->community, cx->dirbase, fh, maxrev, 0);
        ctx->redraw = true;
    } else {
        vmsg(err_no_rev);
        ctx->redraw_footer_lines = 1;
    }
    return 0;
}

static int
pvrb_cmd_mail(cmd_ctx_t *ctx) {
    int maxrev;
    pvrb_ctx *cx = (pvrb_ctx *)ctx->priv;
    fileheader_t *fh = &cx->records[ctx->total - ctx->curr - 1];
    const char *err_no_rev = "抱歉，本文歷史資料已被系統清除。";

    maxrev = tc_revisions(cx->community, cx->dirbase, fh);
    if (maxrev < 1) {
        vmsg(err_no_rev);
        ctx->redraw_footer_lines = 1;
    } else {
        char revfname[PATHLEN];
        char ans[3];
        tc_revision_file(cx->community, cx->dirbase, fh, maxrev, revfname,
                         sizeof(revfname));
        getdata(b_lines-2, 0, "確定要把此份文件回存至信箱嗎? [y/N]: ",
                ans, sizeof(ans), LCECHO);
        if (*ans == 'y') {
            if (mail_send_file(cuser.userid, fh->title,
                               revfname, RECYCLE_BIN_OWNER) == 0) {
                vmsg("儲存完成，請至信箱檢查備忘錄信件");
            } else {
                vmsg("儲存失敗，請至 " BN_BUGREPORT " 看板報告，謝謝");
                ctx->quit = true;
                return 0;
            }
        }
        ctx->redraw_footer_lines = 3;
    }
    return 0;
}

static int
pvrb_cmd_search(cmd_ctx_t *ctx) {
    pvrb_ctx *cx = (pvrb_ctx *)ctx->priv;
    int newloc = pvrb_search(tolower((unsigned char)ctx->key), ctx->curr, ctx->total, cx);
    ctx->redraw_footer_lines = 2;
    if (newloc == PSB_NA)
        return 0;
    if (newloc >= 0)
        ctx->curr = newloc;
    else
        vmsg("找不到符合的資料。");
    return 0;
}

static const cmd_t pvrb_cmds[] = {
    { KEY_ENTER, "選擇", "檢視回收筒文章內容或歷史版本", pvrb_cmd_view, 0, CMD_PRIO_MAX, true },
    { KEY_RIGHT, NULL, NULL, pvrb_cmd_view, 0, CMD_PRIO_NONE, true },
    { 'r', NULL, NULL, pvrb_cmd_view, 0, CMD_PRIO_NONE, true },
    { 'x', "存入信箱", "將文章最新版本存入個人信箱", pvrb_cmd_mail, 0, CMD_PRIO_HIGH, true },
    { 'X', NULL, NULL, pvrb_cmd_mail, 0, CMD_PRIO_NONE, true },
    { '/', "搜尋", "搜尋標題關鍵字", pvrb_cmd_search, 0, CMD_PRIO_NORM, true },
    { 'a', NULL, "搜尋作者帳號", pvrb_cmd_search, 0, CMD_PRIO_NONE, true },
    { 'A', NULL, NULL, pvrb_cmd_search, 0, CMD_PRIO_NONE, true },
    { '#', NULL, "搜尋文章代碼 (AID)", pvrb_cmd_search, 0, CMD_PRIO_NONE, true },
    { 'n', NULL, "尋找下一筆符合項目", pvrb_cmd_search, 0, CMD_PRIO_NONE, true },
    { 0, NULL, NULL, NULL, 0, CMD_PRIO_NONE }
};

// The trash of a mailbox, from its backend in BoF (mailbox.svc or the files).
typedef struct {
    const char *mailbox;
    fileheader_t *records;      // by the time they were deleted, as listed
} pvmt_ctx;

static int
pvmt_header(PSB_CTX *ctx) {
    vs_draw_hdr2(RECYCLE_BIN_NAME, "個人信箱");
    move(1, 0);
    outs("按 u 或 x 把信放回信箱。\n");
    psb_render_header_columns(ctx, NULL);
    return 0;
}

static int
pvmt_renderer(int i, PSB_CTX *ctx) {
    pvmt_ctx *cx = (pvmt_ctx*) ctx->cmd.priv;
    fileheader_t *fh = &cx->records[i];
    char num[32];

    SNPRINTF(num, "%06d", i + 1);
    render_columns(ctx, "", num, fh->date, fh->owner, fh->title);
    return 0;
}

static int
pvmt_cmd_view(cmd_ctx_t *ctx) {
    pvmt_ctx *cx = (pvmt_ctx *)ctx->priv;
    fileheader_t *fh = &cx->records[ctx->curr];
    bof_private_message_ref_t ref = { .bbs_mailbox = cx->mailbox,
                                      .bbs_filename = fh->filename };
    char path[PATHLEN];

    scratch_path(path, sizeof(path), "trash");
    if (bof_bbs_get_private_message_file(&ref, path) == BOF_OK) {
        more(path, YEA);
        ctx->redraw = true;
    } else {
        vmsg("找不到這封信。");
        ctx->redraw_footer_lines = 1;
    }
    unlink(path);
    return 0;
}

static int
pvmt_cmd_restore(cmd_ctx_t *ctx) {
    pvmt_ctx *cx = (pvmt_ctx *)ctx->priv;
    fileheader_t *fh = &cx->records[ctx->curr];
    bof_private_message_ref_t ref = { .bbs_mailbox = cx->mailbox,
                                      .bbs_filename = fh->filename };
    bof_actor_t me = { .name = cuser.userid, .from = fromhost };
    char ans[3];

    getdata(b_lines - 2, 0, "確定要把這封信放回信箱嗎? [y/N]: ",
            ans, sizeof(ans), LCECHO);
    if (*ans == 'y') {
        if (bof_delete_private_message(&me, &ref, 0) == BOF_OK) {
            vmsg("已放回信箱。");
            ctx->quit = true;
            return 0;
        }
        vmsg("放回失敗。");
    }
    ctx->redraw_footer_lines = 3;
    return 0;
}

static const cmd_t pvmt_cmds[] = {
    { KEY_ENTER, "閱讀", "閱讀信件", pvmt_cmd_view, 0, CMD_PRIO_MAX, true },
    { KEY_RIGHT, NULL, NULL, pvmt_cmd_view, 0, CMD_PRIO_NONE, true },
    { 'r', NULL, NULL, pvmt_cmd_view, 0, CMD_PRIO_NONE, true },
    { 'u', "放回", "把信放回信箱", pvmt_cmd_restore, 0, CMD_PRIO_HIGH, true },
    { 'x', NULL, NULL, pvmt_cmd_restore, 0, CMD_PRIO_NONE, true },
    { 'X', NULL, NULL, pvmt_cmd_restore, 0, CMD_PRIO_NONE, true },
    { 0, NULL, NULL, NULL, 0, CMD_PRIO_NONE }
};

int
psb_mail_trash(const char *mailbox) {
    pvmt_ctx cx = { .mailbox = mailbox };
    PSB_CTX ctx = {
        .cmd = {
            .curr = 0,
            .total = 0,
            .priv = (void*)&cx,
            .caption = RECYCLE_BIN_NAME,
        },
        .header_lines = 3,
        .footer_lines = 2,
        .cols = PVRB_COLS,
        .vcols = pvrb_coldefs,
        .col_paddings = 2,
        .header = pvmt_header,
        .renderer = pvmt_renderer,
        .cmds = pvmt_cmds,
    };
    bof_get_private_messages_t req = {
        .bbs_mailbox = mailbox, .bbs_trash = 1, .limit = PVRB_LIMIT_NUMBER,
    };
    bof_private_message_t *pms;
    bof_post_t *posts;
    int count = 0, i;

    pms = calloc(PVRB_LIMIT_NUMBER, sizeof(*pms));
    posts = calloc(PVRB_LIMIT_NUMBER, sizeof(*posts));
    cx.records = calloc(PVRB_LIMIT_NUMBER, sizeof(fileheader_t));
    if (!pms || !posts || !cx.records) {
        free(pms);
        free(posts);
        free(cx.records);
        return FULLUPDATE;
    }
    for (i = 0; i < PVRB_LIMIT_NUMBER; i++)
        pms[i].bbs_header = &posts[i];
    if (bof_get_private_messages(&req, pms, &count, NULL) != BOF_OK ||
        count <= 0) {
        free(pms);
        free(posts);
        free(cx.records);
        vmsg("目前" RECYCLE_BIN_NAME "無任何內容。");
        return FULLUPDATE;
    }
    for (i = 0; i < count; i++)
        bof_post_export(&cx.records[i], &posts[i]);
    free(pms);
    free(posts);
    ctx.cmd.total = count;
    psb_main(&ctx);
    free(cx.records);
    return DIRCHANGED;
}

static int
pvrb_welcome() {
    // warning screen!
    static char is_first_enter_pvrb = 1;

    if (is_first_enter_pvrb) {
        is_first_enter_pvrb = 0;
        clear();
        move(2, 0);
        outs(ANSI_COLOR(1;36)
"  歡迎使用 " TIME_CAPSULE_NAME " " RECYCLE_BIN_NAME "!\n\n" ANSI_RESET
"  提醒您: (1) 所有的資料僅供參考，站方不保證此處為完整的電磁記錄。\n"
"          (2) 所有的資料都可能不定期由系統清除掉。\n"
"          (3) 目前提供簡易的單向搜尋: / a # 分別可搜尋標題/作者/"
              "AID文章代碼\n"
"              n 可以找下一個符合搜尋的項目 (暫無向前搜尋)\n" ANSI_RESET
"   Mini FAQ:\n\n"
"   Q: 要轉回個人信箱真麻煩! 為什麼不能作的方便點?\n"
"   A: 回收筒是提供少量救援及查驗用，刻意作成不便於大量回復以避免濫用。\n\n"
"   Q: 通常檔案會保留多久?\n"
"   A: 看板約3~4週，信箱約2~3週，另外篇數也有上限(依系統負載動態調整)。\n\n"
"   Q: 哪些地方有回收筒可用?\n"
"   A: 目前開放個人信箱(所有用戶)跟看板/精華區文章(板主限定)。\n"
"      精華區子目錄暫不支援。\n\n"
            );
        doupdate();
        pressanykey();
    }
    return 0;
}

int
psb_recycle_bin(const char *community, const char *base, const char *title) {
    int nrecords = 0, viewbase = 0;
    pvrb_ctx pvrbctx = {
        .community = community,
        .dirbase = base,
        .subject = title,
    };
    PSB_CTX ctx = {
        .cmd = {
            .curr = 0,
            .total = 0,
            .priv = (void*)&pvrbctx,
            .caption = "已刪檔案",
        },
        .header_lines = 3,
        .footer_lines = 2,
        .allow_pbs_version_message = 1,
        .cols = PVRB_COLS,
        .vcols = pvrb_coldefs,
        .col_paddings = 2,
        .header = pvrb_header,
        .renderer = pvrb_renderer,
        .cmds = pvrb_cmds,
    };

    // The records of the recycle bin: of a board through bof.
    bof_bbs_list_archived_posts_t lreq = {
        .community = community, .bbs_dir = base, .limit = 1,
    };
    bof_post_t one, *posts;
    bof_bbs_list_archived_posts_response_t lres = { .posts = &one };
    nrecords = bof_bbs_list_archived_posts(&lreq, &lres) == BOF_OK ?
               lres.bbs_total : 0;
    if (nrecords <= 0) {
        vmsg("目前" RECYCLE_BIN_NAME "內無任何內容。");
        return FULLUPDATE;
    }

    pvrb_welcome();

    // truncate on large size
    if (nrecords > PVRB_LIMIT_NUMBER) {
        viewbase = nrecords - PVRB_LIMIT_NUMBER;
        nrecords -= viewbase;
    }
    ctx.cmd.total = nrecords;

    pvrbctx.records = (fileheader_t*) malloc (sizeof(fileheader_t) * nrecords);
    if (!pvrbctx.records) {
        vmsgf("內部錯誤，請至" BN_BUGREPORT "看板報告，謝謝");
        return FULLUPDATE;
    }
    lreq.start = viewbase;
    lreq.limit = nrecords;
    memset(pvrbctx.records, 0, sizeof(fileheader_t) * nrecords);
    if ((posts = lres.posts = calloc(nrecords, sizeof(*posts))) &&
        bof_bbs_list_archived_posts(&lreq, &lres) == BOF_OK &&
        lres.count == nrecords)
        for (int i = 0; i < nrecords; i++)
            bof_post_export(&pvrbctx.records[i], &posts[i]);
    free(posts);
    psb_main(&ctx);
    free(pvrbctx.records);
    return DIRCHANGED;
}

///////////////////////////////////////////////////////////////////////////
// Comment Management by commentd (USE_COMMENTD): the list of commentd,
// for the moderators to remove comments, where they are not managed
// through bof (CONFIG_COMMENT_MODERATION).

#ifdef USE_COMMENTD
typedef struct {
    void *cmctx;
    // The post, for the modlog.
    const fileheader_t *fh;
} pvcd_ctx;

static int
pvcd_header(PSB_CTX *ctx GCC_UNUSED) {
    vs_draw_hdr2("推文管理", "移除推文");
    move(1, 0);
    vbar(ANSI_REVERSE "  編 號 | 作  者     | 內  容");
    return 0;
}

static int
pvcd_renderer(int i, PSB_CTX *ctx) {
    pvcd_ctx *cx = (pvcd_ctx*) ctx->cmd.priv;
    int curr = ctx->cmd.curr;
    const CommentBodyReq *resp = CommentsRead(cx->cmctx, i);
    char msg[sizeof(resp->msg)];
    if (!resp)
        return 0;
    // msg is as commentd replays it. Keep control sequences, control bytes
    // and broken multibyte characters off the screen, but clean only this
    // copy: deleting matches the record's msg against the post's text.
    if (resp->type >= 0) {
        memcpy(msg, resp->msg, sizeof(msg) - 1);
        msg[sizeof(msg) - 1] = '\0';
        strip_control_sequence(msg, msg);
        mbs_sanitize(msg, sizeof(msg));
    }
    prints("%c %06d %-12.12s %s",
           (i == curr) ? '>' : ' ',
           i + 1,
           resp->userid,
           (resp->type >= 0) ? msg : (ANSI_COLOR(0;30;47) "<已移除>" ANSI_RESET));
    return 0;
}

static int
pvcd_cmd_delete(cmd_ctx_t *ctx) {
    pvcd_ctx *cx = (pvcd_ctx *)ctx->priv;
    char reason[40];
    const CommentBodyReq *resp = CommentsRead(cx->cmctx, ctx->curr);
    const CommentKeyReq *key = CommentsGetKeyReq(cx->cmctx);
    if (!resp || resp->type < 0 || !key)
        return 0;
    // Asking in a full screen form.
    ctx->redraw = true;
    char msg[sizeof(resp->msg)];
    memcpy(msg, resp->msg, sizeof(msg) - 1);
    msg[sizeof(msg) - 1] = '\0';
    strip_control_sequence(msg, msg);
    mbs_sanitize(msg, sizeof(msg));
    int y = modlog_form(key->board, "移除推文");
    mvprints(y, 0, "%-12.12s %s", resp->userid, msg);
    // The reason is also put in the post.
    y = modlog_ask_reason(key->board, y + 2, reason, sizeof(reason));
    if (y < 0)
        return 0;
    bof_modlog_t log;
    bbs_modlog_init(&log, BOF_MODLOG_REMOVE_COMMENT, resp->userid);
    bof_modlog_add_post(&log, BOF_POST(cx->fh));
    // What was removed, for the audit record.
    bbs_modlog_add_audit(&log, "推文", "%s", msg);
    y = modlog_preview(y, key->board, reason, &log) + 1;
    char ans[3];
    getdata(y, 0, "確定要移除嗎？ (y/N) ", ans, sizeof(ans), LCECHO);
    if (ans[0] == 'y') {
        // bof also puts it in the modlog.
        if (CommentsDeleteFromTextFile(cx->cmctx, ctx->curr, reason,
                                       &log) != 0)
            vmsg(bof_fail_msg("移除失敗。可能原文已被修改。"));
    }
    return 0;
}

static int
pvcd_cmd_acl(cmd_ctx_t *ctx) {
    pvcd_ctx *cx = (pvcd_ctx *)ctx->priv;
    const CommentKeyReq *key = CommentsGetKeyReq(cx->cmctx);
    const CommentBodyReq *resp = CommentsRead(cx->cmctx, ctx->curr);
    // commentd replays what its clients sent: check the ID (the ACL code
    // asserts on an invalid one) and take its stored case, as board.c does.
    if (resp) {
        char uid[IDLEN + 1] = "";
        _Static_assert(sizeof(uid) == sizeof(resp->userid), "userid size");
        // An ID that fills the field without its NUL is invalid too.
        if (strnlen(resp->userid, sizeof(resp->userid)) < sizeof(uid))
            strcpy(uid, resp->userid);
        if (!is_validuserid(uid) || !searchuser(uid, uid))
            vmsg("該使用者帳號不存在");
        else
            edit_user_acl_for_board(uid, key->board);
    }
    ctx->redraw = true;
    return 0;
}

static const cmd_t pvcd_cmds[] = {
    { 'd', "移除", "移除選取的推文並記錄原因", pvcd_cmd_delete, 0, CMD_PRIO_MAX, true },
    { KEY_DEL, NULL, NULL, pvcd_cmd_delete, 0, CMD_PRIO_NONE, true },
    { 'U', "快速禁言", "設定該推文作者的看板禁言權限", pvcd_cmd_acl, 0, CMD_PRIO_HIGH, true },
    { 0, NULL, NULL, NULL, 0, CMD_PRIO_NONE }
};

static int
pvcd_welcome() {
    clear();
    vs_hdr2("移除推文", "警告");
    move(2, 0);
    // This must be a outs because we have '%' inside.
    outs(ANSI_COLOR(1;31)
"  這是移除推文的界面。\n\n" ANSI_RESET
"  提醒您: (1) 移除推文界面顯示的內容是來自於獨立的資料庫，所以不會有\n"
"              原作者修文假造推文內容的問題。但也因此，若原推文被修改\n"
"              使得內容不同時(或是假推文)則此界面就無法移除。\n\n"
"          (2) 移除推文會從檔案前面開始找看起來作者跟內文相同的第一筆。\n"
"              目前沒辦法100%確認找到正確的位置，但起碼內文是相同的。\n\n"
        "");
    pressanykey();
    return 0;
}

int
psb_commentd_manager(const char *board, const fileheader_t *fh) {
    pvcd_ctx pvcmctx = {
        NULL,
        fh,
    };
    PSB_CTX ctx = {
        .cmd = {
            .curr = 0,
            .total = 0,
            .priv = (void*)&pvcmctx,
            .caption = "推文管理",
        },
        .header_lines = 2,
        .footer_lines = 2,
        .allow_pbs_version_message = 0,
        .header = pvcd_header,
        .renderer = pvcd_renderer,
        .cmds = pvcd_cmds,
    };
    pvcmctx.cmctx = CommentsOpen(board, fh->filename);
    if (!pvcmctx.cmctx) {
        vmsg("系統錯誤，請至 " BN_BUGREPORT " 報告。");
        return FULLUPDATE;
    }
    ctx.cmd.total = CommentsGetCount(pvcmctx.cmctx);
    if (ctx.cmd.total){
        pvcd_welcome();
        psb_main(&ctx);
    } else {
        vmsg("此文章無推文資料。");
    }
    CommentsClose(pvcmctx.cmctx);
    return DIRCHANGED;
}
#endif

///////////////////////////////////////////////////////////////////////////
// Comment Management: the comments of a post, through bof, for the
// current user (their own: edit, delete) or for the moderators (all:
// remove, ban the author, history). bof does not care about the UI: how
// many lines an edit may have is the caller's choice (one in the files of
// a board, several where the backend keeps comments apart).

// Comments are read by pages of this many.
#define PVCM_PAGE (256)

typedef struct {
    const char *board;
    const char *direct;
    int ent;
    fileheader_t *fh;       // the post; its record follows the changes
    bool mine;              // only the current user's comments
    bool multiline;         // edits may have several lines
    bool changed;
    int count;
    bof_comment_t *comments;    // all of them, to free()
    char find_key;          // '/' (content) or 'a' (creator) in a search, or 0
    char find_str[STRLEN];
    int *found;             // indexes in comments, in a search
    int n_found;
} pvcm_ctx;

// s in one line for the screen ("a / b" for lines a and b), without
// control codes or broken characters.
void
psb_comment_line(char *dst, size_t sz, const char *s)
{
    size_t n = 0;

    if (!sz)
        return;
    for (; *s && n + 4 < sz; s++) {
        if (*s != '\n' && *s != '\r') {
            dst[n++] = *s;
        } else if (n >= 3 && strncmp(dst + n - 3, " / ", 3) != 0) {
            memcpy(dst + n, " / ", 3);
            n += 3;
        }
    }
    while (n >= 3 && strncmp(dst + n - 3, " / ", 3) == 0)
        n -= 3;
    dst[n] = '\0';
    strip_control_sequence(dst, dst);
    mbs_sanitize(dst, sz);
}

static bof_post_ref_t
pvcm_ref_post(const pvcm_ctx *cx, const bof_post_t *post)
{
    bof_post_ref_t ref = {
        .community = cx->board, .bbs_dir = cx->direct, .bbs_index = cx->ent,
        .bbs_header = post,
    };
    return ref;
}
#define pvcm_ref(cx) pvcm_ref_post((cx), BOF_POST((cx)->fh))

// All the comments of a post (by creator, if not NULL), page by page, into
// *out (to free()). Returns how many.
static int
psb_load_comments(const bof_post_ref_t *ref, const char *creator,
                  bof_comment_t **out)
{
    bof_comment_t *all = NULL, *more;
    int n = 0;

    for (int page = 1; (more = realloc(all, (n + PVCM_PAGE) * sizeof(*all)));
         page++) {
        all = more;
        bof_get_comments_t req = {
            .post = *ref, .bbs_creator = creator, .page = page,
            .limit = PVCM_PAGE,
        };
        bof_get_comments_response_t res = { .comments = all + n };
        if (bbs_get_comments(&req, &res) != BOF_OK)
            break;
        n += res.count;
        if (res.count < PVCM_PAGE)
            break;
    }
    *out = all;
    return n;
}

static int
pvcm_load(pvcm_ctx *cx)
{
    bof_post_ref_t ref = pvcm_ref(cx);

    free(cx->comments);
    cx->count = psb_load_comments(&ref, cx->mine ? cuser.userid : NULL,
                                  &cx->comments);
    return cx->count;
}

// The comment at row i, of those listed.
static bof_comment_t *
pvcm_at(const pvcm_ctx *cx, int i)
{
    return &cx->comments[cx->find_key ? cx->found[i] : i];
}

// Exact (case and spaces too), but never from the middle of a character.
static bool
pvcm_has_text(const char *s, const char *key)
{
    size_t n = strlen(key);

    for (; *s; s++) {
        if (strncmp(s, key, n) == 0)
            return true;
        if (!MB_IS_UTF8 && IS_DBCSLEAD(*s) && s[1])
            s++;
    }
    return false;
}

static const char *psb_comment_gone(const bof_comment_t *c);

// Lists only what the search finds. Returns how many; the list stays as it
// was if there is none.
static int
pvcm_find(pvcm_ctx *cx, char key, const char *str)
{
    int n = 0, *found = malloc((cx->count + 1) * sizeof(*found));

    if (!found)
        return 0;
    for (int i = 0; i < cx->count; i++) {
        const bof_comment_t *c = &cx->comments[i];
        // The text of one taken down is not shown, so not searched.
        if (key == 'a' ? strcasecmp(c->creator, str) == 0 :
            !psb_comment_gone(c) && pvcm_has_text(c->content, str))
            found[n++] = i;
    }
    if (!n) {
        free(found);
        return 0;
    }
    free(cx->found);
    cx->found = found;
    cx->n_found = n;
    cx->find_key = key;
    if (str != cx->find_str)
        STRLCPY(cx->find_str, str);
    return n;
}

// After a change: the comments again, and the record of the post.
static void
pvcm_changed(pvcm_ctx *cx, cmd_ctx_t *ctx, const bof_post_t *updated)
{
    cx->changed = true;
    if (updated && cx->ent > 0) {
        bof_post_export(cx->fh, updated);
        post_record_changed(cx->direct, cx->ent, cx->fh);
    }
    ctx->total = pvcm_load(cx);
    if (cx->find_key) {
        int n = pvcm_find(cx, cx->find_key, cx->find_str);
        if (n)
            ctx->total = n;
        else
            cx->find_key = 0;
    }
    if (ctx->curr >= ctx->total)
        ctx->curr = ctx->total > 0 ? ctx->total - 1 : 0;
    if (ctx->total <= 0)
        ctx->quit = true;
}

static int
pvcm_header(PSB_CTX *ctx) {
    pvcm_ctx *cx = (pvcm_ctx *)ctx->cmd.priv;
    vs_draw_hdr2(cx->mine ? "我的" COMMENT_STR : COMMENT_STR "管理",
                 cx->mine ? "修改" COMMENT_STR : "移除" COMMENT_STR);
    if (cx->find_key) {
        move(0, 0);
        clrtoeol();
        prints(ANSI_COLOR(1;37;44) " 搜尋%s: %s (%d/%d 則) " ANSI_RESET,
               cx->find_key == 'a' ? "作者" : "內容", cx->find_str,
               cx->n_found, cx->count);
    }
    move(1, 0);
    vbar(ANSI_REVERSE "  樓 層 | 作  者     | 內  容");
    return 0;
}

// What a comment taken down shows instead; removed if also deleted.
static const char *
psb_comment_gone(const bof_comment_t *c)
{
    return c->removed ? ANSI_COLOR(0;30;47) "<已移除>" ANSI_RESET :
           c->deleted ? ANSI_COLOR(0;30;47) "<已刪除>" ANSI_RESET : NULL;
}

static int
pvcm_renderer(int i, PSB_CTX *ctx) {
    pvcm_ctx *cx = (pvcm_ctx *)ctx->cmd.priv;
    const bof_comment_t *c = pvcm_at(cx, i);
    char line[sizeof(c->content)];

    if (psb_comment_gone(c))
        strlcpy(line, psb_comment_gone(c), sizeof(line));
    else
        psb_comment_line(line, sizeof(line), c->content);
    prints("%c %6d %-12.12s %s", (i == ctx->cmd.curr) ? '>' : ' ',
           c->bbs_floor, c->creator, line);
    return 0;
}

// Whether the board lets the current user change their comments on fh:
// not where they could not comment (as comment() checks), nor on boards
// that keep comments as they are; moderators may.
static bool
pvcm_allowed(const char *board, const fileheader_t *fh)
{
    int bid = getbnum(board);
    boardheader_t *bp = bid > 0 ? getbcache(bid) : NULL;

    // Read-only for everyone, moderators too: they remove comments in
    // the comment management (Ctrl-E, V), not here.
    if (bp && (bp->brdattr & BRD_COMMENT_READONLY)) {
        vmsg("本看板禁止修改或刪除" COMMENT_STR "。");
        return false;
    }
    if (CBRD_IS_BM())
        return true;
    // Where they could not comment, by the rules bof keeps.
    bof_denial_t why = BOF_DENIED_NONE;
    if (!bp)
        return true;
    switch (user_can(BOF_CAN_CREATE_COMMENT, bid, fh, &why)) {
    case BOF_OK:
        return true;
    case BOF_ERR_BBS_BOF_UNAVAILABLE:
        vmsg(MSG_ACCESS_DOWN);
        return false;
    default:
        break;
    }
    switch (why) {
    case BOF_DENIED_NO_COMMENTS:
        vmsg("抱歉, 禁止" COMMENT_STR);
        break;
    case BOF_DENIED_DELETED:
        vmsg("本文已刪除");
        break;
    default:
        vmsg("您目前無法在此看板" COMMENT_STR "。");
        break;
    }
    return false;
}

// Lemmy's EditComment, by its creator.
static int
pvcm_cmd_edit(cmd_ctx_t *ctx) {
    pvcm_ctx *cx = (pvcm_ctx *)ctx->priv;
    bof_comment_t *c = pvcm_at(cx, ctx->curr);
    char msg[sizeof(c->content)];

    ctx->redraw = true;
    if (psb_comment_gone(c)) {
        vmsg("已刪除或移除的" COMMENT_STR "無法修改。");
        return 0;
    }
    if (strcasecmp(c->creator, cuser.userid) != 0) {
        vmsg("只有原作者可以修改" COMMENT_STR "。");
        return 0;
    }
    if (!pvcm_allowed(cx->board, cx->fh) ||
        !archive_agree(cx->fh, "修改" COMMENT_STR, ARCHIVE_EDIT_COST))
        return 0;
    // A comment of several rows (kept by nest.svc, or made on the web) is
    // edited as such, never flattened into one line; one that does not fit
    // the editor is left alone.
    int rows = vtextarea_rows(c->content, COMMENT_LINE_LEN);
    if (cx->multiline || rows > 1) {
        if (rows > VTEXTAREA_MAX_ROWS) {
            vmsg("這則" COMMENT_STR "太長，無法在這裡修改。");
            return 0;
        }
        strlcpy(msg, c->content, sizeof(msg));
        // One line starts as one line; several go straight to the area.
        vtextarea_opts_t opts = {
            .line_prompt = ANSI_COLOR(1;36) "請編輯" COMMENT_STR "內容" ANSI_RESET
                " (Tab/Ctrl-I 改為多行)",
            .prompt = ANSI_COLOR(1;36) "請編輯" COMMENT_STR "內容" ANSI_RESET
                " (Enter換行, ^Y刪行, ^X送出, ^C取消)",
            .caption = " 修改" COMMENT_STR " ",
            .max_rows = rows > COMMENT_MAX_LINES ? rows : COMMENT_MAX_LINES,
            .width = COMMENT_LINE_LEN,
            .paragraphs = true,
        };
        if (vtextarea(msg, sizeof(msg), &opts) <= 0)
            return 0;
    } else {
        // Within the room of the old content, so the line keeps its shape.
        int len = c->bbs_width + 1;
        if (len > (int)sizeof(msg))
            len = sizeof(msg);
        if (len < 2) {
            vmsg("這則" COMMENT_STR "沒有可以修改的空間。");
            return 0;
        }
        if (!getdata_str(b_lines - 1, 0, "新內容: ", msg, len, DOECHO,
                         c->content))
            return 0;
    }
    if (!msg[0] || strcmp(msg, c->content) == 0)
        return 0;
    if (content_check(CONTENT_KIND_COMMENT, NULL, 0, 0, NULL, NULL, msg))
        return 0;

    bof_actor_t me = mbbsd_actor(cx->board, false);
    bof_edit_comment_t req = {
        .post = pvcm_ref(cx), .bbs_floor = c->bbs_floor,
        .bbs_creator = c->creator, .bbs_old_content = c->content,
        .content = msg, .bbs_allow_archived = in_archive(),
    };
    bof_post_t updated;
    bof_comment_response_t res = { .bbs_header = &updated };
    if (!archive_charge(cx->fh, "修改" COMMENT_STR, ARCHIVE_EDIT_COST,
                        cx->fh->title)) {
        vmsg("您身上的" MONEYNAME "不夠，沒有修改。");
        return 0;
    }
    bof_error_t err = bbs_edit_comment(&me, &req, &res);
    if (err != BOF_OK && err != BOF_ERR_COULDNT_UPDATE_POST)
        archive_refund(cx->fh, "修改" COMMENT_STR, ARCHIVE_EDIT_COST, cx->fh->title);
    switch (err) {
    case BOF_OK:
        pvcm_changed(cx, ctx, &updated);
        vmsg(COMMENT_STR "已修改。");
        break;
    case BOF_ERR_COULDNT_UPDATE_POST:
        pvcm_changed(cx, ctx, NULL);
        vmsg(COMMENT_STR "已修改，但文章列表未能更新。");
        break;
    case BOF_ERR_COULDNT_UPDATE_COMMENT:
    case BOF_ERR_COULDNT_FIND_COMMENT:
        vmsg(COMMENT_STR "已被修改、刪除或移除，請重新進入。");
        break;
    case BOF_ERR_LOCKED:
        vmsg("文章已封存或隱藏，無法修改" COMMENT_STR "。");
        break;
    default:
        vmsg(bof_fail_msg("修改" COMMENT_STR "失敗。"));
        break;
    }
    return 0;
}

// Lemmy's DeleteComment, by its creator.
static int
pvcm_cmd_delete(cmd_ctx_t *ctx) {
    pvcm_ctx *cx = (pvcm_ctx *)ctx->priv;
    const bof_comment_t *c = pvcm_at(cx, ctx->curr);

    ctx->redraw = true;
    if (psb_comment_gone(c) || !pvcm_allowed(cx->board, cx->fh))
        return 0;
    if (strcasecmp(c->creator, cuser.userid) != 0) {
        vmsg("只能刪除自己的" COMMENT_STR "。");
        return 0;
    }
    if (vans("確定要刪除此" COMMENT_STR "嗎？[y/N] ") != 'y')
        return 0;
    bof_actor_t me = mbbsd_actor(cx->board, false);
    bof_delete_comment_t req = {
        .post = pvcm_ref(cx), .bbs_floor = c->bbs_floor,
        .bbs_creator = c->creator, .bbs_content = c->content, .deleted = 1,
    };
    bof_post_t updated;
    bof_comment_response_t res = { .bbs_header = &updated };
    switch (bbs_delete_comment(&me, &req, &res)) {
    case BOF_OK:
        pvcm_changed(cx, ctx, &updated);
        vmsg(COMMENT_STR "已刪除。");
        break;
    case BOF_ERR_COULDNT_UPDATE_POST:
        pvcm_changed(cx, ctx, NULL);
        vmsg(COMMENT_STR "已刪除。");
        break;
    case BOF_ERR_BBS_STORAGE_NOT_SUPPORTED:
        vmsg("目前的系統不支援刪除自己的" COMMENT_STR "。");
        break;
    default:
        vmsg(bof_fail_msg("刪除" COMMENT_STR "失敗。"));
        break;
    }
    return 0;
}

// Mails the removed comment text to its author, like bof.svc RemoveComment.
static void
mail_removed_comment(const char *board, const bof_post_t *fh,
                     const bof_comment_t *c, const char *reason)
{
    static const bof_actor_t system = { .name = "" };
    char post_title[TTLEN + 1], title[TTLEN + 1];
    char body[sizeof(c->content) + 512];
    bof_post_t mfh = { 0 };
    bof_private_message_t pm = { .bbs_header = &mfh };

    if (!c->creator[0] || strcasecmp(c->creator, cuser.userid) == 0)
        return;
    UTF8_TO_STORAGE(fh->name, post_title, sizeof(post_title));
    SNPRINTF(title, "移除" COMMENT_STR ": %s", post_title);
    int n = snprintf(body, sizeof(body),
                     "您在 %s 看板文章「%s」的" COMMENT_STR "已被移除。\n",
                     board, post_title);
    if (reason && reason[0] && n > 0 && n < (int)sizeof(body))
        n += snprintf(body + n, sizeof(body) - n, "原因: %s\n", reason);
    if (n > 0 && n < (int)sizeof(body))
        n += snprintf(body + n, sizeof(body) - n,
                      "原文供您留存：\n\n%s\n", c->content);
    if (n < 0)
        return;
    if (n >= (int)sizeof(body))
        n = (int)sizeof(body) - 1;
    bof_create_private_message_t req = {
        .recipient = c->creator, .content = body, .content_len = (size_t)n,
        .bbs_title = title, .bbs_owner = OWNER_NOTICE, .bbs_creator = "",
    };
    if (bbs_create_private_message(&system, &req, &pm) == BOF_OK)
        ipc_alert_send(c->creator, ALERT_NEW_MAIL, 0);
}

// Lemmy's RemoveComment of c on the post at ref, by the moderators, with
// the reason (asked) in the modlog; updated gets the record of the post.
// Returns BOF_OK, the error, or -1 if given up.
static int
psb_remove_comment(const bof_post_ref_t *ref, const bof_comment_t *c,
                   bof_post_t *updated) {
    const char *board = ref->community;
    char reason[MODLOG_REASON_LEN] = "", msg[sizeof(c->content)], ans[3];

    // As in Lemmy, one its creator deleted may still be removed.
    if (c->removed || !CBRD_IS_BM())
        return -1;
    psb_comment_line(msg, sizeof(msg), c->content);
    int y = modlog_form(board, "移除" COMMENT_STR);
    mvprints(y, 0, "%-12.12s %s", c->creator, msg);
    // The reason is also put in the post.
    if ((y = modlog_ask_reason(board, y + 2, reason, sizeof(reason))) < 0)
        return -1;
    bof_modlog_t log;
    bbs_modlog_init(&log, BOF_MODLOG_REMOVE_COMMENT, c->creator);
    bof_modlog_add_post(&log, ref->bbs_header);
    // What was removed, for the audit record.
    bbs_modlog_add_audit(&log, COMMENT_STR, "%s", msg);
    y = modlog_preview(y, board, reason, &log) + 1;
    getdata(y, 0, "確定要移除嗎？ (y/N) ", ans, sizeof(ans), LCECHO);
    if (ans[0] != 'y')
        return -1;

    // bof also puts it in the modlog.
    bof_actor_t me = mbbsd_actor(board, false);
    bof_remove_comment_t req = {
        .post = *ref, .removed = 1, .bbs_floor = c->bbs_floor,
        .bbs_vote = c->bbs_vote, .bbs_author = c->creator,
        .bbs_content = c->content, .reason = reason, .bbs_modlog = &log,
    };
    bof_comment_response_t res = { .bbs_header = updated };
    bof_error_t err = bbs_remove_comment(&me, &req, &res);
    switch (err) {
    case BOF_OK:
        mail_removed_comment(board, ref->bbs_header, c, reason);
        vmsg(COMMENT_STR "已移除。");
        break;
    case BOF_ERR_COULDNT_FIND_COMMENT:
        vmsg(bof_fail_msg("移除失敗。可能原文已被修改。"));
        break;
    default:
        vmsg(bof_fail_msg("移除失敗。"));
        break;
    }
    return err;
}

static int
pvcm_cmd_remove(cmd_ctx_t *ctx) {
    pvcm_ctx *cx = (pvcm_ctx *)ctx->priv;
    bof_post_ref_t ref = pvcm_ref(cx);
    bof_post_t updated;

    ctx->redraw = true;
    if (psb_remove_comment(&ref, pvcm_at(cx, ctx->curr), &updated) == BOF_OK)
        pvcm_changed(cx, ctx, &updated);
    return 0;
}

// bof.svc mails the text of removed comments to their authors, up to this
// many comments.
#define PVCM_MAIL_MAX (20)

// Removes all the comments listed: what a search found, or else every one.
static int
pvcm_cmd_remove_all(cmd_ctx_t *ctx) {
    pvcm_ctx *cx = (pvcm_ctx *)ctx->priv;
    bool all = !cx->find_key;
    char reason[MODLOG_REASON_LEN] = "", ans[3];
    int n = 0, mailed = 0, removed;
    int *floors;

    ctx->redraw = true;
    if (!CBRD_IS_BM())
        return 0;
    if (!(floors = malloc(ctx->total * sizeof(*floors)))) {
        vmsg("系統忙碌中，請稍後再試。");
        return 0;
    }
    for (int i = 0; i < ctx->total; i++) {
        const bof_comment_t *c = pvcm_at(cx, i);
        if (!psb_comment_gone(c))
            floors[n++] = c->bbs_floor;
    }
    if (!n) {
        free(floors);
        vmsg("這裡的" COMMENT_STR "都已經移除或刪除了。");
        return 0;
    }

    int y = modlog_form(cx->board, all ? "移除全部" COMMENT_STR :
                                         "移除搜尋到的" COMMENT_STR);
    if (all)
        mvprints(y, 0, ANSI_COLOR(1;31) "警告: 目前不在搜尋結果中，"
                 "會移除本文的全部 %d 則" COMMENT_STR "！" ANSI_RESET, n);
    else
        mvprints(y, 0, "搜尋%s「%s」找到的 %d 則" COMMENT_STR "會全部移除。",
                 cx->find_key == 'a' ? "作者" : "內容", cx->find_str, n);
    if (n > PVCM_MAIL_MAX)
        mvprints(y + 1, 0, ANSI_COLOR(1;33) "超過 %d 則，不會寄回原文。"
                 ANSI_RESET, PVCM_MAIL_MAX);
    else
        mvouts(y + 1, 0, "移除後，原文會寄回各作者的信箱。");
    if ((y = modlog_ask_reason(cx->board, y + 3, reason,
                               sizeof(reason))) < 0) {
        free(floors);
        return 0;
    }
    bof_modlog_t log;
    bbs_modlog_init(&log, BOF_MODLOG_REMOVE_COMMENTS, n);
    bof_modlog_add_post(&log, BOF_POST(cx->fh));
    y = modlog_preview(y, cx->board, reason, &log) + 1;
    char prompt[STRLEN];
    SNPRINTF(prompt, "確定要移除%s %d 則嗎？ (y/N) ", all ? "全部" : "這", n);
    getdata(y, 0, prompt, ans, sizeof(ans), LCECHO);
    if (ans[0] != 'y') {
        free(floors);
        return 0;
    }
    outmsg("處理中，請稍候...");
    refresh();
    bofsvc_post_t post = {
        .community = cx->board, .bbs_post_file = cx->fh->filename,
    };
    removed = bofsvc_remove_comments(cuser.userid, fromhost, &post, floors, n,
                                     reason, &mailed);
    free(floors);
    // An error (e.g. a timeout) does not tell that none was removed.
    pvcm_changed(cx, ctx, NULL);
    if (cx->ent > 0)
        post_record_changed(cx->direct, cx->ent, cx->fh);
    if (removed < 0) {
        post_failed("無法移除" COMMENT_STR);
    } else if (mailed) {
        vmsgf("已移除 %d 則" COMMENT_STR "，並寄信給 %d 位作者。", removed, mailed);
    } else {
        vmsgf("已移除 %d 則" COMMENT_STR "。", removed);
    }
    return 0;
}

// Lemmy's RemoveComment with removed: false, by the moderators. Only
// backends that keep comments apart (nest.svc, which also keeps their
// revisions) can bring one back; a comment its creator deleted cannot.
static int
pvcm_cmd_restore(cmd_ctx_t *ctx) {
    pvcm_ctx *cx = (pvcm_ctx *)ctx->priv;
    const bof_comment_t *c = pvcm_at(cx, ctx->curr);
    char reason[MODLOG_REASON_LEN] = "", ans[3];
    bof_comment_revision_t *rev;
    bof_error_t err;

    ctx->redraw = true;
    if (!CBRD_IS_BM())
        return 0;
    if (!c->removed) {
        vmsg(c->deleted ? "原作者自刪的" COMMENT_STR "無法恢復。" :
                          "此" COMMENT_STR "沒有被移除。");
        return 0;
    }
    if (!(rev = calloc(1, sizeof(*rev))))
        return 0;
    bof_get_comment_revisions_t probe = {
        .post = pvcm_ref(cx), .bbs_floor = c->bbs_floor, .limit = 1,
    };
    bof_get_comment_revisions_response_t pres = { .revisions = rev };
    err = bbs_get_comment_revisions(&probe, &pres);
    free(rev);
    if (err == BOF_ERR_BBS_STORAGE_NOT_SUPPORTED) {
        vmsg("本站" COMMENT_STR "只存在文章檔案中，無法恢復。");
        return 0;
    }

    int y = modlog_form(cx->board, "恢復" COMMENT_STR);
    mvprints(y, 0, "%-12.12s " COMMENT_STR " #%d", c->creator, c->bbs_floor);
    if ((y = modlog_ask_reason(cx->board, y + 2, reason, sizeof(reason))) < 0)
        return 0;
    bof_modlog_t log;
    bbs_modlog_init(&log, BOF_MODLOG_RESTORE_COMMENT, c->creator);
    bof_modlog_add_post(&log, BOF_POST(cx->fh));
    y = modlog_preview(y, cx->board, reason, &log) + 1;
    getdata(y, 0, "確定要恢復嗎？ (y/N) ", ans, sizeof(ans), LCECHO);
    if (ans[0] != 'y')
        return 0;

    bof_actor_t me = mbbsd_actor(cx->board, false);
    bof_remove_comment_t req = {
        .post = pvcm_ref(cx), .removed = 0, .bbs_floor = c->bbs_floor,
        .bbs_author = c->creator, .reason = reason, .bbs_modlog = &log,
    };
    bof_post_t updated;
    bof_comment_response_t res = { .bbs_header = &updated };
    switch (bbs_remove_comment(&me, &req, &res)) {
    case BOF_OK:
        pvcm_changed(cx, ctx, &updated);
        vmsg(COMMENT_STR "已恢復。");
        break;
    case BOF_ERR_COULDNT_UPDATE_POST:
        pvcm_changed(cx, ctx, NULL);
        vmsg(COMMENT_STR "已恢復。");
        break;
    case BOF_ERR_BBS_STORAGE_NOT_SUPPORTED:
        vmsg("本站" COMMENT_STR "只存在文章檔案中，無法恢復。");
        break;
    case BOF_ERR_COULDNT_FIND_COMMENT:
        vmsg(COMMENT_STR "已被恢復或修改，請重新進入。");
        break;
    default:
        vmsg(bof_fail_msg("恢復失敗。"));
        break;
    }
    return 0;
}

static int
pvcm_cmd_acl(cmd_ctx_t *ctx) {
    pvcm_ctx *cx = (pvcm_ctx *)ctx->priv;
    const bof_comment_t *c = pvcm_at(cx, ctx->curr);
    char uid[IDLEN + 1] = "";

    ctx->redraw = true;
    if (!CBRD_IS_BM())
        return 0;
    // Check the ID (the ACL code asserts on an invalid one) and take its
    // stored case, as board.c does.
    if (strnlen(c->creator, sizeof(c->creator)) < sizeof(uid))
        strlcpy(uid, c->creator, sizeof(uid));
    if (!is_validuserid(uid) || !searchuser(uid, uid))
        vmsg("該使用者帳號不存在");
    else
        edit_user_acl_for_board(uid, cx->board);
    return 0;
}

// The revisions of a comment (Discourse's post_revisions), where the
// backend keeps them.
static int
pvcm_cmd_history(cmd_ctx_t *ctx) {
    pvcm_ctx *cx = (pvcm_ctx *)ctx->priv;
    const bof_comment_t *c = pvcm_at(cx, ctx->curr);
    bof_comment_revision_t *revs;
    char *buf;
    size_t cap = 4096, len = 0;
    int n;

    ctx->redraw = true;
    if (!CBRD_IS_BM())
        return 0;
    if (!(revs = calloc(PVCM_PAGE, sizeof(*revs))))
        return 0;
    bof_get_comment_revisions_t req = {
        .post = pvcm_ref(cx), .bbs_floor = c->bbs_floor, .limit = PVCM_PAGE,
    };
    bof_get_comment_revisions_response_t res = { .revisions = revs };
    bof_error_t err = bbs_get_comment_revisions(&req, &res);
    if (err == BOF_ERR_BBS_STORAGE_NOT_SUPPORTED) {
        vmsg("本站" COMMENT_STR "沒有另外保存修訂歷史。");
    } else if (err != BOF_OK || res.count <= 0) {
        vmsg("此" COMMENT_STR "沒有修訂歷史。");
    } else if ((buf = malloc(cap))) {
        len = snprintf(buf, cap, ANSI_COLOR(1;36) "【" COMMENT_STR "修訂歷史】" ANSI_RESET
                       " %s " COMMENT_STR " #%d (%s)\n\n", cx->board, c->bbs_floor,
                       c->creator);
        // Newest first.
        for (n = res.count - 1; n >= 0; n--) {
            const bof_comment_revision_t *r = &revs[n];
            // What the backend gives, without control codes.
            char editor[sizeof(r->editor)], reason[sizeof(r->reason)];
            char content[sizeof(r->content)];
            psb_comment_line(editor, sizeof(editor), r->editor);
            psb_comment_line(reason, sizeof(reason), r->reason);
            strlcpy(content, r->content, sizeof(content));
            strip_control_sequence(content, content);
            mbs_sanitize(content, sizeof(content));
            size_t need = strlen(content) + 512;
            if (len + need >= cap) {
                char *nb = realloc(buf, (len + need) * 2);
                if (!nb)
                    break;
                buf = nb;
                cap = (len + need) * 2;
            }
            len += snprintf(buf + len, cap - len,
                            ANSI_COLOR(1;33) "#%d" ANSI_RESET " %s %s %s%s%s\n"
                            "%s\n\n", r->number, Cdatelite((time_t)r->edited_at), editor,
                            r->removed ? "移除" :
                            r->deleted ? "刪除" :
                            r->bbs_restored ? "恢復" : "修改",
                            reason[0] ? " 理由: " : "", reason, content);
        }
        more_inmemory(buf, (int)len, YEA);
        free(buf);
    }
    free(revs);
    return 0;
}

static int
pvcm_cmd_search(cmd_ctx_t *ctx) {
    pvcm_ctx *cx = (pvcm_ctx *)ctx->priv;
    char key = ctx->key == '/' ? '/' : 'a';
    char str[sizeof(cx->find_str)] = "";

    ctx->redraw = true;
    if (getdata(b_lines - 1, 0, key == 'a' ? "搜尋作者帳號: " : "搜尋內容: ",
                str, key == 'a' ? IDLEN + 1 : (int)sizeof(str), DOECHO) < 1)
        return 0;
    int n = pvcm_find(cx, key, str);
    if (!n) {
        vmsg("找不到符合的" COMMENT_STR "。");
        return 0;
    }
    ctx->total = n;
    ctx->curr = 0;
    return 0;
}

// Leaves the search, at the same comment, or else the list.
static int
pvcm_cmd_quit(cmd_ctx_t *ctx) {
    pvcm_ctx *cx = (pvcm_ctx *)ctx->priv;

    if (!cx->find_key) {
        ctx->quit = true;
        return 0;
    }
    ctx->curr = cx->found[ctx->curr];
    ctx->total = cx->count;
    cx->find_key = 0;
    ctx->redraw = true;
    return 0;
}

static const cmd_t pvcm_user_cmds[] = {
    { KEY_ENTER, "修改", "修改" COMMENT_STR "內容", pvcm_cmd_edit, 0, CMD_PRIO_MAX, true },
    { 'e', NULL, NULL, pvcm_cmd_edit, 0, CMD_PRIO_NONE, true },
    { 'E', NULL, NULL, pvcm_cmd_edit, 0, CMD_PRIO_NONE, true },
    { 'd', "刪除", "刪除" COMMENT_STR, pvcm_cmd_delete, 0, CMD_PRIO_HIGH, true },
    { KEY_DEL, NULL, NULL, pvcm_cmd_delete, 0, CMD_PRIO_NONE, true },
    { 0, NULL, NULL, NULL, 0, CMD_PRIO_NONE }
};

static const cmd_t pvcm_mod_cmds[] = {
    { 'd', "移除", "移除選取的" COMMENT_STR "並記錄原因", pvcm_cmd_remove, 0, CMD_PRIO_MAX, true },
    { KEY_DEL, NULL, NULL, pvcm_cmd_remove, 0, CMD_PRIO_NONE, true },
    { 'D', "全刪", "移除搜尋到的" COMMENT_STR "，不在搜尋中則是全部", pvcm_cmd_remove_all, 0, CMD_PRIO_HIGH, true },
    { 'r', "恢復", "恢復被移除的" COMMENT_STR, pvcm_cmd_restore, 0, CMD_PRIO_HIGH, true },
    { 'U', "快速禁言", "設定該" COMMENT_STR "作者的看板禁言權限", pvcm_cmd_acl, 0, CMD_PRIO_HIGH, true },
    { '~', "歷史", "檢視" COMMENT_STR "修訂歷史", pvcm_cmd_history, 0, CMD_PRIO_NORM, true },
    { 'h', NULL, NULL, pvcm_cmd_history, 0, CMD_PRIO_NONE, true },
    { 'H', NULL, NULL, pvcm_cmd_history, 0, CMD_PRIO_NONE, true },
    { '/', "搜尋", "搜尋" COMMENT_STR "內容 (完全相同的文字)", pvcm_cmd_search, 0, CMD_PRIO_HIGH, true },
    { 'a', "找作者", "搜尋作者帳號的所有" COMMENT_STR, pvcm_cmd_search, 0, CMD_PRIO_HIGH, true },
    { KEY_LEFT, "離開", "離開搜尋或本畫面", pvcm_cmd_quit, 0, CMD_PRIO_QUIT },
    { 'q', NULL, NULL, pvcm_cmd_quit, 0, CMD_PRIO_NONE },
    { 'Q', NULL, NULL, pvcm_cmd_quit, 0, CMD_PRIO_NONE },
    { 0, NULL, NULL, NULL, 0, CMD_PRIO_NONE }
};

static void
pvcm_welcome() {
    clear();
    vs_hdr2(COMMENT_STR "管理", "說明");
    move(2, 0);
    outs(ANSI_COLOR(1;33)
"  這是移除違規" COMMENT_STR "的界面。\n\n" ANSI_RESET
"  提醒您: (1) 移除的" COMMENT_STR "會留下移除的註記與原因，並記在看板的管理記錄。\n\n"
"          (2) " COMMENT_STR "只存在文章檔案中的看板，原作者修改文章時可能改到" COMMENT_STR "\n"
"              的樣子；" COMMENT_STR "另外保存的看板則沒有這個問題。\n\n"
        "");
    pressanykey();
}

static int
pvcm_main(const char *board, const char *direct, int ent, fileheader_t *fh,
          bool mine, bool multiline) {
    pvcm_ctx *cx = calloc(1, sizeof(*cx));
    int changed;

    if (!cx) {
        vmsg("系統忙碌中，請稍後再試。");
        return 0;
    }
    cx->board = board;
    cx->direct = direct;
    cx->ent = ent;
    cx->fh = fh;
    cx->mine = mine;
    cx->multiline = multiline;
    PSB_CTX ctx = {
        .cmd = {
            .curr = 0,
            .total = pvcm_load(cx),
            .priv = (void *)cx,
            .caption = mine ? "我的" COMMENT_STR : COMMENT_STR "管理",
        },
        .header_lines = 2,
        .footer_lines = 2,
        .allow_pbs_version_message = 0,
        .header = pvcm_header,
        .renderer = pvcm_renderer,
        .cmds = mine ? pvcm_user_cmds : pvcm_mod_cmds,
    };
    if (ctx.cmd.total > 0) {
        if (!mine)
            pvcm_welcome();
        psb_main(&ctx);
    } else {
        vmsg(mine ? "您在此文章沒有" COMMENT_STR "。" : "此文章沒有" COMMENT_STR "。");
    }
    changed = cx->changed;
    free(cx->found);
    free(cx->comments);
    free(cx);
    return changed;
}

// The current user edits or deletes their comments on a post; multiline:
// edits may have several lines. Returns 1 if any changed.
int
psb_comment_editor(const char *board, const char *direct, int ent,
                   fileheader_t *fh, int multiline) {
    return pvcm_main(board, direct, ent, fh, true, multiline);
}

// The moderators remove comments of a post.
int
psb_comment_manager(const char *board, const char *direct, int ent,
                    fileheader_t *fh) {
    return pvcm_main(board, direct, ent, fh, false, false) ? DIRCHANGED :
                                                             FULLUPDATE;
}

// Whether the current user has comments on the post.
int
psb_has_my_comments(const char *board, const char *direct, int ent,
                    const fileheader_t *fh) {
    bof_comment_t c;
    bof_get_comments_t req = {
        .post = { .community = board, .bbs_dir = direct, .bbs_index = ent,
                  .bbs_header = BOF_POST(fh )},
        .bbs_creator = cuser.userid, .limit = 1,
    };
    bof_get_comments_response_t res = { .comments = &c };
    return bbs_get_comments(&req, &res) == BOF_OK && res.count > 0;
}

///////////////////////////////////////////////////////////////////////////
// Reports: picking a comment to report, and the queue of reports of a
// board for its moderators (bof_*_report*()).

typedef struct {
    bof_comment_t *comments;    // all of them, to free()
    bool *tagged;
    int ntagged, max;
    bool done;
} pvpc_ctx;

static int
pvpc_header(PSB_CTX *ctx) {
    pvpc_ctx *cx = (pvpc_ctx *)ctx->cmd.priv;
    char mid[STRLEN];

    snprintf(mid, sizeof(mid), "選擇要檢舉的" COMMENT_STR " (已選 %d/%d)",
             cx->ntagged, cx->max);
    vs_draw_hdr2("檢舉" COMMENT_STR, mid);
    move(1, 0);
    vbar(ANSI_REVERSE "   樓 層 | 作  者     | 內  容");
    return 0;
}

static int
pvpc_renderer(int i, PSB_CTX *ctx) {
    pvpc_ctx *cx = (pvpc_ctx *)ctx->cmd.priv;
    const bof_comment_t *c = &cx->comments[i];
    char line[sizeof(c->content)];

    psb_comment_line(line, sizeof(line), c->content);
    prints("%c%c%6d %-12.12s %s", (i == ctx->cmd.curr) ? '>' : ' ',
           cx->tagged[i] ? '*' : ' ', c->bbs_floor, c->creator,
           psb_comment_gone(c) ? psb_comment_gone(c) : line);
    return 0;
}

// Tags (or untags) the comment, up to max of them.
static int
pvpc_cmd_tag(cmd_ctx_t *ctx) {
    pvpc_ctx *cx = (pvpc_ctx *)ctx->priv;
    int i = ctx->curr;

    ctx->redraw = true;
    if (!cx->tagged[i] && psb_comment_gone(&cx->comments[i])) {
        vmsg("此" COMMENT_STR "已被刪除或移除。");
        return 0;
    }
    if (!cx->tagged[i] && cx->ntagged >= cx->max) {
        vmsgf("一次最多檢舉 %d 則" COMMENT_STR "。", cx->max);
        return 0;
    }
    cx->tagged[i] = !cx->tagged[i];
    cx->ntagged += cx->tagged[i] ? 1 : -1;
    if (ctx->curr + 1 < ctx->total)
        ctx->curr++;
    return 0;
}

// Reports the tagged comments, or the one at the cursor if none is.
static int
pvpc_cmd_pick(cmd_ctx_t *ctx) {
    pvpc_ctx *cx = (pvpc_ctx *)ctx->priv;

    if (!cx->ntagged) {
        if (psb_comment_gone(&cx->comments[ctx->curr])) {
            vmsg("此" COMMENT_STR "已被刪除或移除。");
            ctx->redraw = true;
            return 0;
        }
        cx->tagged[ctx->curr] = true;
        cx->ntagged = 1;
    }
    cx->done = true;
    ctx->quit = true;
    return 0;
}

static const cmd_t pvpc_cmds[] = {
    { KEY_ENTER, "檢舉", "檢舉標記的" COMMENT_STR " (沒有標記時為選取的)", pvpc_cmd_pick, 0, CMD_PRIO_MAX, true },
    { ' ', "標記", "標記或取消標記，可一次檢舉多則", pvpc_cmd_tag, 0, CMD_PRIO_HIGH, true },
    { 't', NULL, NULL, pvpc_cmd_tag, 0, CMD_PRIO_NONE, true },
    { 0, NULL, NULL, NULL, 0, CMD_PRIO_NONE }
};

int
psb_pick_comments(const char *board, const char *direct, int ent,
                  const fileheader_t *fh, bof_comment_t *out, int max) {
    pvpc_ctx *cx = calloc(1, sizeof(*cx));
    int n = 0;

    if (!cx)
        return 0;
    cx->max = max;
    bof_post_ref_t ref = {
        .community = board, .bbs_dir = direct, .bbs_index = ent,
        .bbs_header = BOF_POST(fh),
    };
    int count = psb_load_comments(&ref, NULL, &cx->comments);
    PSB_CTX ctx = {
        .cmd = { .curr = 0, .priv = (void *)cx, .caption = "檢舉" COMMENT_STR },
        .header_lines = 2,
        .footer_lines = 2,
        .allow_pbs_version_message = 0,
        .header = pvpc_header,
        .renderer = pvpc_renderer,
        .cmds = pvpc_cmds,
    };
    if (count > 0 && (cx->tagged = calloc(count, sizeof(bool)))) {
        ctx.cmd.total = count;
        psb_main(&ctx);
        for (int i = 0; cx->done && i < count && n < max; i++)
            if (cx->tagged[i])
                out[n++] = cx->comments[i];
    } else if (count <= 0) {
        vmsg("此文章沒有" COMMENT_STR "。");
    }
    free(cx->tagged);
    free(cx->comments);
    free(cx);
    return n;
}

#define PVRQ_MAX (500)

// The reports of one post or comment, listed as one item (as Reddit's
// modqueue does): the newest is reports[first].
typedef struct {
    int first;
    int count, open;
} pvrq_item;

typedef struct {
    const char *board;
    int all;            // also the resolved ones
    int site;           // those that violate the site rules, on all boards
    int show_creator;   // who reported, for the site's admins only
    int nreports;
    bof_report_t reports[PVRQ_MAX];
    pvrq_item items[PVRQ_MAX];
} pvrq_ctx;

static const char *
pvrq_board(const pvrq_ctx *cx, const bof_report_t *r) {
    return r->bbs_community[0] ? r->bbs_community : cx->board;
}

static int
pvrq_same_item(const bof_report_t *a, const bof_report_t *b) {
    return a->type == b->type && a->bbs_floor == b->bbs_floor &&
        strcmp(a->bbs_post_file, b->bbs_post_file) == 0 &&
        strcmp(a->bbs_community, b->bbs_community) == 0;
}

// The kind of a reason (REPORT_KIND_*, the words before ": ") into kind,
// and what was said with it; other reasons are a kind of their own, so the
// same words (e.g. the presets of Lemmy's clients) are counted together.
static const char *
pvrq_kind(const char *reason, char *kind, size_t sz) {
    static const char * const kinds[] = {
        REPORT_KIND_RULES, REPORT_KIND_SITE, REPORT_KIND_SPAM,
    };

    for (size_t i = 0; i < ARRAY_SIZE(kinds); i++) {
        size_t n = strlen(kinds[i]);
        if (strncmp(reason, kinds[i], n) == 0 &&
            (!reason[n] || strncmp(reason + n, ": ", 2) == 0)) {
            strlcpy(kind, kinds[i], sz);
            return reason[n] ? reason + n + 2 : "";
        }
    }
    strlcpy(kind, reason, sz);
    return "";
}

// The short name of a kind, for the list.
static const char *
pvrq_kind_short(const char *kind) {
    if (strcmp(kind, REPORT_KIND_RULES) == 0)
        return "板規";
    if (strcmp(kind, REPORT_KIND_SITE) == 0)
        return "站規";
    if (strcmp(kind, REPORT_KIND_SPAM) == 0)
        return "廣告";
    return "其他";
}

// Loads the reports and returns how many items they are about.
static int
pvrq_load(pvrq_ctx *cx) {
    bof_list_reports_t req = {
        .community = cx->site ? NULL : cx->board,
        .unresolved_only = !cx->all, .limit = PVRQ_MAX,
    };
    bof_list_reports_response_t res = { .reports = cx->reports };
    bof_actor_t me = mbbsd_user_actor();
    int nitems = 0;

    cx->nreports = bbs_list_reports(&me, &req, &res) == BOF_OK ? res.count : 0;
    for (int i = 0; i < cx->nreports; i++) {
        const bof_report_t *r = &cx->reports[i];
        int j;
        for (j = 0; j < nitems; j++)
            if (pvrq_same_item(&cx->reports[cx->items[j].first], r))
                break;
        if (j == nitems)
            cx->items[nitems++] = (pvrq_item){ .first = i };
        cx->items[j].count++;
        cx->items[j].open += !r->resolved;
    }
    return nitems;
}

static void
pvrq_reload(pvrq_ctx *cx, cmd_ctx_t *ctx) {
    ctx->total = pvrq_load(cx);
    if (ctx->curr >= ctx->total)
        ctx->curr = ctx->total > 0 ? ctx->total - 1 : 0;
    ctx->redraw = true;
}

static int
pvrq_header(PSB_CTX *ctx) {
    pvrq_ctx *cx = (pvrq_ctx *)ctx->cmd.priv;
    vs_draw_hdr2(cx->site ? "檢舉處理 (全站站規)" : "檢舉處理",
                 cx->all ? "全部檢舉" : "未處理檢舉");
    move(1, 0);
    vbar(ANSI_REVERSE "  件數 狀態   對象       理由 / 標題");
    return 0;
}

// Cuts s to cols columns (Big5: one per byte), keeping whole characters;
// with ellipsis, ends with one when it cut.
static void
pvrq_fit(char *s, int cols, bool ellipsis) {
    static const char dots[] = "…";

    if (cols < 0)
        cols = 0;
    if ((int)strlen(s) <= cols)
        return;
    if (ellipsis && cols >= (int)sizeof(dots) - 1) {
        s[cols - (sizeof(dots) - 1)] = '\0';
        mbs_safe_trim(s);
        strcat(s, dots);
    } else {
        s[cols] = '\0';
        mbs_safe_trim(s);
    }
}

// The lines of a report a reporter may mark at most.
#define PICK_LINES_MAX (20)

// A small pager of the post at path (control codes stripped, each line cut
// to the screen) to mark the lines to report: Enter on the first, then on
// the last. from and to get them (1-based), quote what they say. Returns 1
// if marked, 0 if given up.
int
psb_pick_lines(const char *title, const char *path, int *from, int *to,
               char *quote, size_t qsz) {
    char **lines = NULL, buf[ANSILINELEN];
    int n = 0, cap = 0, cur = 0, top = 0, mark = -1, ret = 0;
    FILE *fp = fopen(path, "r");

    if (!fp)
        return 0;
    while (n < 5000 && fgets(buf, sizeof(buf), fp)) {
        buf[strcspn(buf, "\r\n")] = '\0';
        strip_control_sequence(buf, buf);
        if (n == cap) {
            char **more = realloc(lines, (cap = cap ? cap * 2 : 256) *
                                  sizeof(*lines));
            if (!more)
                break;
            lines = more;
        }
        if (!(lines[n] = strdup(buf)))
            break;
        n++;
    }
    fclose(fp);
    if (!n)
        vmsg("文章沒有內容。");
    while (n > 0) {
        int rows = b_lines - 1;
        int lo = mark < 0 ? cur : (mark < cur ? mark : cur);
        int hi = mark < 0 ? cur : (mark < cur ? cur : mark);

        if (cur < top)
            top = cur;
        if (cur >= top + rows)
            top = cur - rows + 1;
        clear();
        vs_hdr2("檢舉文章", title);
        for (int i = 0; i < rows && top + i < n; i++) {
            int k = top + i;
            char line[ANSILINELEN];
            strlcpy(line, lines[k], sizeof(line));
            pvrq_fit(line, t_columns - 7, false);
            move(1 + i, 0);
            if (mark >= 0 && k >= lo && k <= hi)
                outs(ANSI_REVERSE);
            prints("%c%4d %s" ANSI_RESET, k == cur ? '>' : ' ', k + 1, line);
        }
        vs_footer(" 檢舉 ", mark < 0 ?
                  " (↑↓)移動 (Enter)從這行開始 (q)取消 " :
                  " (↑↓)移到結束的行 (Enter)確定 (←)重選開始 (q)取消 ");
        switch (vkey()) {
        case KEY_UP: case 'k':
            if (cur > 0)
                cur--;
            break;
        case KEY_DOWN: case 'j':
            if (cur < n - 1)
                cur++;
            break;
        case KEY_PGUP:
            cur = cur > rows ? cur - rows : 0;
            break;
        case KEY_PGDN: case ' ':
            cur = cur + rows < n ? cur + rows : n - 1;
            break;
        case KEY_HOME:
            cur = 0;
            break;
        case KEY_END: case '$':
            cur = n - 1;
            break;
        case KEY_ENTER:
            if (mark < 0) {
                mark = cur;
                break;
            }
            if (hi - lo + 1 > PICK_LINES_MAX) {
                vmsgf("一次最多標出 %d 行。", PICK_LINES_MAX);
                break;
            }
            *from = lo + 1;
            *to = hi + 1;
            quote[0] = '\0';
            for (int k = lo; k <= hi; k++) {
                if (k > lo)
                    strlcat(quote, "\n", qsz);
                strlcat(quote, lines[k], qsz);
            }
            mbs_safe_trim(quote);
            ret = 1;
            goto done;
        case KEY_LEFT: case KEY_ESC:
            if (mark < 0)
                goto done;
            mark = -1;
            break;
        case 'q': case Ctrl('C'):
            goto done;
        }
    }
done:
    for (int i = 0; i < n; i++)
        free(lines[i]);
    free(lines);
    return ret;
}

static int
pvrq_renderer(int i, PSB_CTX *ctx) {
    pvrq_ctx *cx = (pvrq_ctx *)ctx->cmd.priv;
    const pvrq_item *it = &cx->items[i];
    const bof_report_t *r = &cx->reports[it->first];
    char target[16], head[STRLEN], reason[sizeof(r->reason)];
    char title[sizeof(r->original_post_name)], by[STRLEN];

    if (r->type == BOF_REPORT_COMMENT)
        snprintf(target, sizeof(target), COMMENT_STR " #%d", r->bbs_floor);
    else
        strlcpy(target, "文章", sizeof(target));
    snprintf(head, sizeof(head), "%s%s%s", cx->site ? r->bbs_community : "",
             cx->site ? " " : "",
             r->violates_instance_rules && !cx->site ? "[站規] " : "");
    snprintf(by, sizeof(by), "%s%s", cx->show_creator ? " " : "",
             cx->show_creator ? r->creator : "");
    // Of several reports, how many of each kind, e.g. "板規3 廣告1".
    if (it->count > 1) {
        const char *names[4] = { NULL };
        int counts[4] = { 0 }, n = 0;
        char kind[sizeof(r->reason)];
        reason[0] = '\0';
        for (int k = it->first; k < cx->nreports; k++) {
            if (!pvrq_same_item(&cx->reports[k], r))
                continue;
            pvrq_kind(cx->reports[k].reason, kind, sizeof(kind));
            const char *s = pvrq_kind_short(kind);
            int j;
            for (j = 0; j < n && strcmp(names[j], s) != 0; j++)
                ;
            if (j == n)
                names[n++] = s;
            counts[j]++;
        }
        for (int j = 0; j < n; j++) {
            char one[16];
            snprintf(one, sizeof(one), "%s%s%d", j ? " " : "", names[j],
                     counts[j]);
            strlcat(reason, one, sizeof(reason));
        }
    } else {
        strip_control_sequence(reason, r->reason);
    }
    strip_control_sequence(title, r->original_post_name);
    // After "> nnnn status target ": the reason up to half of the rest,
    // then the title.
    int rest = t_columns - 1 - 25 - (int)strlen(head) - (int)strlen(by);
    pvrq_fit(reason, (t_columns - 1 - 25) / 2 - (int)strlen(head), true);
    pvrq_fit(title, rest - (int)strlen(reason) - 3, false);
    prints("%c %4d %s %-10s %s%s / %s%s", (i == ctx->cmd.curr) ? '>' : ' ',
           it->count,
           it->open ? ANSI_COLOR(1;31) "未處理" ANSI_RESET : "已處理",
           target, head, reason, title, by);
    return 0;
}

// The record of a post in dir by its file name (M., L. or X., as locking
// renames it), searched from the newest; its index, or 0.
static int
pvrq_find_post(const char *dir, const char *file, fileheader_t *out) {
    fileheader_t buf[64];
    int n = get_num_records(dir, sizeof(fileheader_t));

    if (!file[0])
        return 0;
    for (int end = n; end > 0; end -= 64) {
        int start = end > 64 ? end - 63 : 1;
        int got = get_fileheaders(dir, buf, start, end - start + 1);
        for (int k = got - 1; k >= 0; k--) {
            if (buf[k].filename[0] && strcmp(buf[k].filename + 1, file + 1) == 0) {
                *out = buf[k];
                return start + k;
            }
        }
    }
    return 0;
}

// The content of a post as it was reported, from nest.svc, into path: it
// keeps a revision when the content is replaced (edited, deleted or
// removed), at that time, so the content reported is the first revision
// kept after the report. Returns 1 if so, 0 if none is (the content is as
// reported), or -1 if it cannot tell.
static int
pvrq_reported_version(const char *board, const char *dir,
                      const bof_report_t *r, char *path, size_t sz) {
    bof_bbs_post_revision_t revs[64];
    fileheader_t fh;

    memset(&fh, 0, sizeof(fh));
    strlcpy(fh.filename, r->bbs_post_file, sizeof(fh.filename));
    bof_list_post_revisions_t req = {
        .post = { .community = board, .bbs_dir = dir, .bbs_header = BOF_POST(&fh )},
        .limit = 64,
    };
    bof_list_post_revisions_response_t res = { .revisions = revs };
    for (;;) {
        if (bbs_list_post_revisions(&req, &res) != BOF_OK)
            return -1;
        for (int k = 0; k < res.count; k++)
            if (revs[k].edited_at > r->published)
                return bof_get_post_revision_file(
                    &req.post, revs[k].number, path, sz) == BOF_OK ? 1 : -1;
        req.start += res.count;
        if (res.count <= 0 || req.start >= res.bbs_total)
            return 0;
    }
}

// The file of the post as it was reported, into path: with nest.svc, the
// body without comments, as it is if nest.svc kept no revision since, else
// the first revision it kept after the report (when the content was
// replaced); without it, the post with its comments while it is unchanged.
// *tmp: path is to unlink after. Returns 0 with *why if there is none.
static int
pvrq_reported_file(const pvrq_ctx *cx, const bof_report_t *r, char *path,
                   size_t sz, int *tmp, const char **why) {
    const char *board = pvrq_board(cx, r);
    char dir[PATHLEN];
    fileheader_t fh;
    int ent;

    *tmp = 0;
    *why = "文章已不存在 (可能已被刪除)。";
    setbdir(dir, board);
    ent = pvrq_find_post(dir, r->bbs_post_file, &fh);
    bof_post_ref_t ref = {
        .community = board, .bbs_dir = dir, .bbs_index = ent,
        .bbs_header = BOF_POST(&fh),
    };
    if (!IS_ENABLED(CONFIG_NEST)) {
        if (ent <= 0 || bof_bbs_get_post_file(&ref, path, sz) != BOF_OK)
            return 0;
        *why = "文章在檢舉後已被修改，無法取得當時的版本；按 L 看最新內容。";
        return bof_bbs_report_matches_post(dir, r);
    }
    int kept = pvrq_reported_version(board, dir, r, path, sz);
    if (kept > 0)
        return 1;
    bof_post_version_t ver;
    if (kept < 0 || ent <= 0)
        return 0;
    scratch_path(path, sz, "report.body");
    if (bof_bbs_get_post_body(&ref, path, &ver) != BOF_OK)
        return 0;
    *tmp = 1;
    return 1;
}

// Shows the post as it was reported (see pvrq_reported_file()).
static void
pvrq_view_reported(const pvrq_ctx *cx, const bof_report_t *r) {
    char path[PATHLEN];
    const char *why;
    int tmp;

    if (!pvrq_reported_file(cx, r, path, sizeof(path), &tmp, &why)) {
        vmsg(why);
        return;
    }
    more(path, YEA);
    if (tmp)
        unlink(path);
}

// Shows the post as it is now, with its comments.
static void
pvrq_view_latest(const pvrq_ctx *cx, const bof_report_t *r) {
    const char *board = pvrq_board(cx, r);
    char dir[PATHLEN], path[PATHLEN];
    fileheader_t fh;
    int ent;

    setbdir(dir, board);
    ent = pvrq_find_post(dir, r->bbs_post_file, &fh);
    bof_post_ref_t ref = {
        .community = board, .bbs_dir = dir, .bbs_index = ent,
        .bbs_header = BOF_POST(&fh),
    };
    if (ent <= 0 || bof_bbs_get_post_file(&ref, path, sizeof(path)) != BOF_OK) {
        vmsg("文章已不存在 (可能已被刪除)。");
        return;
    }
    more(path, YEA);
}

// Resolves all the reports of item i, or opens them again if none is open.
static void
pvrq_resolve(pvrq_ctx *cx, int i) {
    const pvrq_item *it = &cx->items[i];
    const bof_report_t *first = &cx->reports[it->first];
    const char *board = pvrq_board(cx, first);
    bof_actor_t me = mbbsd_actor(board, false);
    int resolved = it->open > 0, failed = 0;

    // Lemmy resolves them one by one too (as its clients do for a post).
    for (int k = it->first; k < cx->nreports; k++) {
        bof_report_t *r = &cx->reports[k];
        if (!pvrq_same_item(r, first) || !r->resolved == !resolved)
            continue;
        bof_resolve_report_t req = {
            .community = board, .type = r->type, .report_id = r->id,
            .resolved = resolved,
        };
        if (bof_resolve_report(&me, &req, NULL) != BOF_OK)
            failed++;
    }
    if (failed)
        vmsg("設定失敗，請稍後再試。");
}

// The record of the post of r, for the actions on it, which work in the
// board the moderator is in (the list of the site shows other boards).
// Its index, or 0 (told why).
static int
pvrq_post_here(const pvrq_ctx *cx, const bof_report_t *r, char *dir,
               fileheader_t *fh) {
    const char *board = pvrq_board(cx, r);
    int ent;

    if (strcasecmp(board, currboard) != 0) {
        vmsg("請到該看板處理。");
        return 0;
    }
    if (!CBRD_IS_BM()) {
        vmsg("只有板主可以處理。");
        return 0;
    }
    setbdir(dir, currboard);
    if ((ent = pvrq_find_post(dir, r->bbs_post_file, fh)) <= 0)
        vmsg("文章已不存在 (可能已被刪除)。");
    return ent;
}

// The comment reported (by its floor) of the post at ref into c; 0 (told
// why) if it is not there.
static int
pvrq_comment(const bof_post_ref_t *ref, int floor, bof_comment_t *c) {
    bof_comment_t *all = NULL;
    int n = psb_load_comments(ref, NULL, &all), found = 0;

    for (int i = 0; i < n && !found; i++)
        if (all[i].bbs_floor == floor) {
            *c = all[i];
            found = 1;
        }
    free(all);
    if (!found)
        vmsg("找不到這則" COMMENT_STR "。");
    return found;
}

// Removes the post or comment reported (which resolves its reports), with
// the usual forms.
static void
pvrq_remove(const pvrq_ctx *cx, const bof_report_t *r) {
    char dir[PATHLEN];
    fileheader_t fh;
    bof_post_t updated;
    bof_comment_t c;
    int ent = pvrq_post_here(cx, r, dir, &fh);

    if (ent <= 0)
        return;
    if (r->type != BOF_REPORT_COMMENT) {
        delete_post_forms(ent, &fh, dir);
        return;
    }
    bof_post_ref_t ref = {
        .community = currboard, .bbs_dir = dir, .bbs_index = ent,
        .bbs_header = BOF_POST(&fh),
    };
    if (!pvrq_comment(&ref, r->bbs_floor, &c))
        return;
    if (psb_comment_gone(&c))
        vmsg("此" COMMENT_STR "已被刪除或移除。");
    else if (psb_remove_comment(&ref, &c, &updated) == BOF_OK) {
        bof_post_export(&fh, &updated);
        post_record_changed(dir, ent, &fh);
    }
}

// Mutes (or unmutes) the author of the post or comment reported.
static void
pvrq_mute(const pvrq_ctx *cx, const bof_report_t *r) {
    char dir[PATHLEN], uid[IDLEN + 1] = "";
    fileheader_t fh;
    bof_comment_t c;
    int ent = pvrq_post_here(cx, r, dir, &fh);

    if (ent <= 0)
        return;
    bof_post_ref_t ref = {
        .community = currboard, .bbs_dir = dir, .bbs_index = ent,
        .bbs_header = BOF_POST(&fh),
    };
    if (r->type == BOF_REPORT_COMMENT) {
        if (!pvrq_comment(&ref, r->bbs_floor, &c))
            return;
        strlcpy(uid, c.creator, sizeof(uid));
    } else {
        strlcpy(uid, fh.owner, sizeof(uid));
    }
    if (!is_validuserid(uid) || !searchuser(uid, uid))
        vmsg("找不到作者的帳號 (例如匿名文章)。");
    else
        edit_user_acl_for_board(uid, currboard);
}

// Draws item i from line y: what was reported, and its reports by kind
// (see pvrq_kind()) with what was said with each. Returns the line below.
static int
pvrq_draw_item(const pvrq_ctx *cx, int i, int y) {
    const pvrq_item *it = &cx->items[i];
    const bof_report_t *r = &cx->reports[it->first];
    char line[ANSILINELEN], kind[sizeof(r->reason)], other[sizeof(r->reason)];
    bool shown[PVRQ_MAX] = { false };
    int hidden = 0;

    strip_control_sequence(line, r->original_post_name);
    pvrq_fit(line, t_columns - 8, false);
    mvprints(y++, 0, "文章: %s", line);
    if (r->type == BOF_REPORT_COMMENT) {
        strip_control_sequence(line, r->original_comment_text);
        pvrq_fit(line, t_columns - 20, false);
        mvprints(y++, 0, COMMENT_STR " #%d: %s", r->bbs_floor, line);
    }
    if (it->open)
        mvprints(y++, 0, "檢舉 %d 件，%d 件未處理:", it->count, it->open);
    else
        mvprints(y++, 0, "檢舉 %d 件，已全部處理:", it->count);
    for (int k = it->first; k < cx->nreports; k++) {
        if (shown[k] || !pvrq_same_item(&cx->reports[k], r))
            continue;
        pvrq_kind(cx->reports[k].reason, kind, sizeof(kind));
        int n = 0;
        for (int j = k; j < cx->nreports; j++) {
            if (!shown[j] && pvrq_same_item(&cx->reports[j], r)) {
                pvrq_kind(cx->reports[j].reason, other, sizeof(other));
                n += strcmp(other, kind) == 0;
            }
        }
        if (y < b_lines - 4) {
            strip_control_sequence(line, kind);
            pvrq_fit(line, t_columns - 12, true);
            mvprints(y++, 2, "%s %d 件", line, n);
        }
        // What was said with each, and (for the site's admins) by whom.
        for (int j = k; j < cx->nreports; j++) {
            const bof_report_t *o = &cx->reports[j];
            if (shown[j] || !pvrq_same_item(o, r))
                continue;
            const char *said = pvrq_kind(o->reason, other, sizeof(other));
            if (strcmp(other, kind) != 0)
                continue;
            shown[j] = true;
            if (!*said && !cx->show_creator)
                continue;
            if (y >= b_lines - 4) {
                hidden++;
                continue;
            }
            strip_control_sequence(line, *said ? said : "(未填)");
            pvrq_fit(line, t_columns - 20, true);
            mvprints(y++, 6, "%s%s%s%s", o->resolved ? "" : "＊", line,
                     cx->show_creator ? " - " : "",
                     cx->show_creator ? o->creator : "");
        }
    }
    if (hidden)
        mvprints(y++, 2, "... 還有 %d 件", hidden);
    return y;
}

// Shows the post as reported from line y to bottom: from its first line,
// or around the lines marked, which stand out. Without the post as it was,
// the lines marked as the report kept them.
static void
pvrq_draw_preview(const pvrq_ctx *cx, const bof_report_t *r, int y,
                  int bottom) {
    char path[PATHLEN], line[ANSILINELEN];
    const char *why;
    int tmp, from = r->bbs_line_from, to = r->bbs_line_to, k = 0;
    FILE *fp;

    move(y++, 0);
    if (from > 0)
        prints(ANSI_COLOR(1;30) "────────── 檢舉時的內文 (標出第 %d～%d 行) "
               "──────────" ANSI_RESET, from, to);
    else
        outs(ANSI_COLOR(1;30) "────────── 檢舉時的內文 ──────────" ANSI_RESET);
    if (!pvrq_reported_file(cx, r, path, sizeof(path), &tmp, &why)) {
        mvouts(y++, 0, why);
        for (const char *p = r->original_post_body; from > 0 && *p &&
             y < bottom;) {
            size_t len = strcspn(p, "\n");
            snprintf(line, sizeof(line), "%.*s", (int)len, p);
            pvrq_fit(line, t_columns - 1, false);
            move(y++, 0);
            outs(ANSI_REVERSE);
            outs(line);
            outs(ANSI_RESET);
            p += len + (p[len] == '\n');
        }
        return;
    }
    // Two lines before the marked ones, for what leads to them.
    int skip = from > 3 ? from - 3 : 0;
    if ((fp = fopen(path, "r"))) {
        while (y < bottom && fgets(line, sizeof(line), fp)) {
            if (++k <= skip)
                continue;
            strip_control_sequence(line, line);
            line[strcspn(line, "\r\n")] = '\0';
            pvrq_fit(line, t_columns - 1, false);
            move(y++, 0);
            if (from > 0 && k >= from && k <= to)
                outs(ANSI_REVERSE);
            outs(line);
            outs(ANSI_RESET);
        }
        fclose(fp);
    }
    if (tmp)
        unlink(path);
}

// The details of item i and the actions on it, until the moderator goes
// back.
static void
pvrq_detail(pvrq_ctx *cx, int i) {
    for (;;) {
        const pvrq_item *it = &cx->items[i];
        const bof_report_t *r = &cx->reports[it->first];
        char footer[STRLEN];

        clear();
        vs_hdr2(r->type == BOF_REPORT_COMMENT ? "檢舉" COMMENT_STR : "檢舉文章",
                pvrq_board(cx, r));
        pvrq_draw_preview(cx, r, pvrq_draw_item(cx, i, 2) + 1, b_lines);
        snprintf(footer, sizeof(footer),
                 " (V)檢舉時版本 (L)最新內容 (d)移除 (r)%s (m)禁言 (←)返回 ",
                 it->open ? "結案" : "重新開啟");
        vs_footer(" 檢舉 ", footer);
        switch (vkey()) {
        case 'v': case 'V':
            pvrq_view_reported(cx, r);
            break;
        case 'l': case 'L':
            pvrq_view_latest(cx, r);
            break;
        case 'r':
            pvrq_resolve(cx, i);
            return;
        case 'd':
            pvrq_remove(cx, r);
            return;
        case 'm':
            pvrq_mute(cx, r);
            break;
        case KEY_LEFT: case 'q': case KEY_ESC: case Ctrl('C'):
            return;
        }
    }
}

static int
pvrq_cmd_view(cmd_ctx_t *ctx) {
    pvrq_ctx *cx = (pvrq_ctx *)ctx->priv;

    pvrq_detail(cx, ctx->curr);
    pvrq_reload(cx, ctx);
    return 0;
}

static int
pvrq_cmd_all(cmd_ctx_t *ctx) {
    pvrq_ctx *cx = (pvrq_ctx *)ctx->priv;

    cx->all = !cx->all;
    ctx->curr = 0;
    pvrq_reload(cx, ctx);
    return 0;
}

static const cmd_t pvrq_cmds[] = {
    { KEY_ENTER, "處理", "檢視這項檢舉與內文，並處理", pvrq_cmd_view, 0, CMD_PRIO_MAX, true },
    { KEY_RIGHT, NULL, NULL, pvrq_cmd_view, 0, CMD_PRIO_NONE, true },
    { 'a', "全部", "切換顯示全部或未處理", pvrq_cmd_all, 0, CMD_PRIO_HIGH },
    { 0, NULL, NULL, NULL, 0, CMD_PRIO_NONE }
};

// The reports of board for its moderators, or (board NULL) those that
// violate the rules of the site, of all boards, for its admins.
static int
pvrq_main(const char *board) {
    pvrq_ctx *cx = calloc(1, sizeof(*cx));

    if (!cx)
        return FULLUPDATE;
    cx->board = board;
    cx->site = !board;
    cx->show_creator = HasUserPerm(PERM_SYSOP | PERM_POLICE);
    PSB_CTX ctx = {
        .cmd = { .curr = 0, .total = pvrq_load(cx), .priv = (void *)cx,
                 .caption = board ? "檢舉處理" : "站規檢舉" },
        .header_lines = 2,
        .footer_lines = 2,
        .allow_pbs_version_message = 0,
        .header = pvrq_header,
        .renderer = pvrq_renderer,
        .cmds = pvrq_cmds,
    };
    if (ctx.cmd.total == 0) {
        // Maybe all are resolved: show them.
        cx->all = 1;
        ctx.cmd.total = pvrq_load(cx);
    }
    if (ctx.cmd.total > 0)
        psb_main(&ctx);
    else
        vmsg(board ? "本看板沒有檢舉。" : "目前沒有違反站規的檢舉。");
    free(cx);
    return FULLUPDATE;
}

int
psb_reports(const char *board) {
    return pvrq_main(board);
}

// The site's admins (and police) handle reports against the rules of the
// site here, out of any board.
int
psb_site_reports(void) {
    if (!user_can_now(BOF_CAN_LIST_REPORTS, 0, NULL))
        return DONOTHING;
    return pvrq_main(NULL);
}

// How many reports of the board are open.
int
board_open_reports(const char *board) {
    bof_report_t r;
    bof_list_reports_t req = {
        .community = board, .unresolved_only = 1, .limit = 1,
    };
    bof_list_reports_response_t res = { .reports = &r };
    bof_actor_t me = mbbsd_user_actor();
    return bbs_list_reports(&me, &req, &res) == BOF_OK ? res.bbs_unresolved : 0;
}

///////////////////////////////////////////////////////////////////////////
// Admin Edit

// Since admin edit is usually rarely used, no need to write dynamic allocation
// for it.
#ifndef MAX_PAE_ENTRIES
#define MAX_PAE_ENTRIES (256)
#endif

typedef struct {
    char *descs[MAX_PAE_ENTRIES];
    char *files[MAX_PAE_ENTRIES];
} pae_ctx;

// Kept const to stay in .rodata / .data.rel.ro and avoid dirtying .data RSS.
static const VCOL pae_coldefs[] = {
    {"", 1, 1, 100},
    {"  編號", 7, 7, 20},
    {"名    稱", 16, 36, 80},
    {"檔    名", 16, 32, 100},
    {0},
};
#define PAE_COLS (ARRAY_SIZE(pae_coldefs) - 1)

static int
pae_header(PSB_CTX *ctx GCC_UNUSED) {
    vs_draw_hdr2("系統檔案", "編輯系統檔案");
    outs("請選取要編輯的檔案後按 Enter 開始修改\n");
    psb_render_header_columns(ctx, NULL);
    return 0;
}

static int
pae_renderer(int i, PSB_CTX *ctx) {
    pae_ctx *cx = (pae_ctx*) ctx->cmd.priv;
    char num[32];
    SNPRINTF(num, "  %3d", i + 1);

    const char *attr = (i == ctx->cmd.curr) ? ANSI_COLOR(41) :
                       dashf(cx->files[i]) ? ANSI_COLOR(1;36) : ANSI_COLOR(1;30);
    char desc[256];
    SNPRINTF(desc, "%s%s", attr, cx->descs[i]);

    char file[256];
    SNPRINTF(file, ANSI_COLOR(1;37) "%s", cx->files[i]);

    render_columns(ctx, "", num, desc, file);
    return 0;
}

static int
pae_cmd_delete(cmd_ctx_t *ctx) {
    pae_ctx *cx = (pae_ctx *)ctx->priv;
    if (vans(TEMPFORMAT(STRLEN, "確定要刪除 %s 嗎？ (y/N) ", cx->descs[ctx->curr])) == 'y') {
        unlink(cx->files[ctx->curr]);
        ctx->redraw = true;
    } else {
        ctx->redraw_footer_lines = 1;
    }
    vmsgf("系統檔案[%s]: %s", cx->files[ctx->curr],
          !dashf(cx->files[ctx->curr]) ?  "刪除成功 " : "未刪除");
    return 0;
}

static int
pae_cmd_edit(cmd_ctx_t *ctx) {
    pae_ctx *cx = (pae_ctx *)ctx->priv;
    int result = veditfile(cx->files[ctx->curr]);
    // log file change
    if (result != EDIT_ABORTED)
    {
        log_filef("log/etc_edit.log",
                  "%s %s # %s\n",
                  cuser.userid,
                  cx->files[ctx->curr],
                  cx->descs[ctx->curr]);
    }
    vmsgf("系統檔案[%s]: %s",
          cx->files[ctx->curr],
          (result == EDIT_ABORTED) ?  "未改變" : "更新完畢");
    // FN_CONF_BANIP should be $BBSHOME/etc/banip.conf
    if (str_ends_with(cx->files[ctx->curr], path_basename(FN_CONF_BANIP))) {
        test_banip_conf(cx->files[ctx->curr]);
    }
    ctx->redraw = true;
    return 0;
}

static const cmd_t pae_cmds[] = {
    { KEY_ENTER, "編輯", "編輯選取的系統檔案", pae_cmd_edit, 0, CMD_PRIO_MAX, true },
    { KEY_RIGHT, NULL, NULL, pae_cmd_edit, 0, CMD_PRIO_NONE, true },
    { 'r', NULL, NULL, pae_cmd_edit, 0, CMD_PRIO_NONE, true },
    { 'e', NULL, NULL, pae_cmd_edit, 0, CMD_PRIO_NONE, true },
    { 'E', NULL, NULL, pae_cmd_edit, 0, CMD_PRIO_NONE, true },
    { KEY_DEL, "刪除", "刪除選取的系統檔案", pae_cmd_delete, 0, CMD_PRIO_HIGH, true },
    { 'd', NULL, NULL, pae_cmd_delete, 0, CMD_PRIO_NONE, true },
    { 0, NULL, NULL, NULL, 0, CMD_PRIO_NONE }
};

int
psb_admin_edit() {
    int i;
    char buf[PATHLEN*2];
    FILE *fp;
    pae_ctx paectx = { {0}, };
    PSB_CTX ctx = {
        .cmd = {
            .curr = 0,
            .total = 0,
            .priv = (void*)&paectx,
            .caption = "系統檔案",
        },
        .header_lines = 4,
        .footer_lines = 2,
        .allow_pbs_version_message = 1,
        .cols = PAE_COLS,
        .vcols = pae_coldefs,
        .col_paddings = 2,

        .header = pae_header,
        .renderer = pae_renderer,
        .cmds = pae_cmds,
    };

    fp = fopen(FN_CONF_EDITABLE, "rt");
    if (!fp) {
	// you can find a sample in sample/etc/editable
	vmsgf("未設定可編輯檔案列表[%s]，請洽系統站長。", FN_CONF_EDITABLE);
	return 0;
    }

    // load the editable file.
    // format: filename [ \t]* description
    while (ctx.cmd.total < MAX_PAE_ENTRIES &&
           fgets(buf, sizeof(buf), fp)) {
        char *k = buf, *v = buf;
        if (!*buf || strchr("#./ \t\n\r", *buf))
            continue;

        // change \t to ' '.
        while (*v) if (*v++ == '\t') *(v-1) = ' ';
        v = strchr(buf, ' ');
        if (v == NULL)
            continue;

        // see if someone is trying to crack
        k = strstr(buf, "..");
        if (k && k < v)
            continue;

	// reject anything outside etc/ folder.
        if (strncmp(buf, "etc/", strlen("etc/")) != 0)
            continue;

        // adjust spaces
        chomp(buf);
        k = buf; *v++ = 0;
        while (*v == ' ') v++;
        trim(k);
        trim(v);

        // add into context
        paectx.files[ctx.cmd.total] = strdup(k);
        paectx.descs[ctx.cmd.total] = strdup(v);
        ctx.cmd.total++;
    }
    if (ctx.cmd.total >= MAX_PAE_ENTRIES)
        vmsg("注意: 您的系統設定已超過或接近預設上限，請洽系統站長加大設定");

    psb_main(&ctx);

    for (i = 0; i < ctx.cmd.total; i++) {
        free(paectx.files[i]);
        free(paectx.descs[i]);
    }
    return 0;
}

