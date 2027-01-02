/*
 * bof_strings.c - the texts of BoF (bof/include/bof_strings.h) on this site.
 *
 * Copyright (c) 2026 Hung-Te Lin (piaip) <hungte@gmail.com>
 * SPDX-License-Identifier: MIT
 */

#include "bbs.h"
#include "../../bof/include/bof_strings.h"
#include "../../site/include/site_strings.h"

const char site_str_security[] = NAME_SECURITY;
const char site_str_owner_notice[] = OWNER_NOTICE;
const char site_str_police[] = NAME_POLICE;
const char site_str_system_police[] = NAME_SYSTEM_POLICE;
const char site_str_owner_system[] = OWNER_SYSTEM;
const char site_str_owner_court[] = OWNER_COURT;
const char site_str_pay_ticket[] = STR_PAY_TICKET;

const char bof_str_set_hidden[] = "公開狀態 (是否隱形)";
const char bof_str_set_hot_when_hidden[] = "隱板時進入十大排行榜";
const char bof_str_set_post_by_others[] = "非看板會員發文";
const char bof_str_set_reply[] = "回應文章";
const char bof_str_set_self_delete[] = "自刪文章";
#if IS_ENABLED(CONFIG_NEST)
const char bof_str_set_comments[] = "留言 (X推文)";
#else
const char bof_str_set_comments[] = "推薦文章 (推文)";
#endif
#if IS_ENABLED(CONFIG_NEST)
const char bof_str_set_comment_edit[] = "[留言] 自刪與修改";
#else
const char bof_str_set_comment_edit[] = "[推文] 自刪與修改";
#endif
const char bof_str_set_rating[] = "評分 (%推噓)";
#if IS_ENABLED(CONFIG_NEST)
const char bof_str_set_downvote[] = "[評分] 噓文";
#else
const char bof_str_set_downvote[] = "噓文";
#endif
const char bof_str_set_minors[] = "未滿十八歲進入";
const char bof_str_set_title[] = "看板標題(敘述)";
const char bof_str_set_petition_limits[] = "預設連署限制 (登入/退文)";
const char bof_str_set_comment_show_ip[] = "推文時記錄來源 IP";
const char bof_str_set_aligned_comment[] = "推文開頭自動對齊";
const char bof_str_set_bm_mask_content[] = "板主刪除部份違規文字";
const char bof_str_set_cplog[] = "轉錄文章自動記錄";
const char bof_str_set_cooldown[] = "冷靜模式";
const char bof_str_set_fast_comment[] = "快速連推文章";
const char bof_str_set_post_limit_logins[] = "[發文條件] 登入次數";
const char bof_str_set_post_limit_badpost[] = "[發文條件] 退文篇數";

const char bof_str_hidden[] = "隱形";
const char bof_str_open_to_all[] = "公開";
const char bof_str_may[] = "可以";
const char bof_str_may_not[] = "不可";
const char bof_str_off[] = "不開放";
const char bof_str_on[] = "開放";
const char bof_str_forbidden[] = "禁止";
const char bof_str_allowed[] = "允許";
const char bof_str_no_limit[] = "無特別限制";
const char bof_str_record_on[] = "自動記錄";
const char bof_str_record_off[] = "不會記錄";
const char bof_str_aligned[] = "對齊";
const char bof_str_unaligned[] = "不用對齊";
const char bof_str_can[] = "可";
const char bof_str_cannot[] = "無法";
const char bof_str_will[] = "會";
const char bof_str_will_not[] = "不會";
const char bof_str_cooldown_on[] = "已設為冷靜模式";
const char bof_str_cooldown_off[] = "未設定";

const char bof_str_limit_logins[] = "登入";
const char bof_str_limit_badpost[] = "退文";
const char bof_str_limit_at_least[] = "次以上";
const char bof_str_limit_at_most[] = "篇以下";

const char bof_str_field_sidebar[] = "編輯進板畫面";
const char bof_str_field_submit_text[] = "發文注意事項";
const char bof_str_field_bbs_modlog_text[] = "看板管理紀錄";
const char bof_str_field_allowed_users[] = "可見會員名單";
const char bof_str_field_poll_allowed_users[] = "投票限制名單";
const char bof_str_field_post_tags[] = "文章類別設定";

const char bof_str_mod_edit_settings[] = "修改看板設定";
const char bof_str_mod_edit_file[] = "編輯看板設定";
const char bof_str_mod_remove_file[] = "刪除看板設定";
const char bof_str_mod_edit_attrs[] = "修改看板屬性";
const char bof_str_mod_edit_perms[] = "修改看板讀寫權限";
const char bof_str_mod_edit_post_limits[] = "修改發文限制";
const char bof_str_mod_edit_petition_limits[] = "修改連署限制";
const char bof_str_mod_edit_moderators[] = "修改板主名單";
const char bof_str_mod_merge_board[] = "合併看板文章";
const char bof_str_mod_rebuild_index[] = "重建文章索引";
const char bof_str_mod_edit_post_title[] = "修改文章標題 (%.5s %s)";
const char bof_str_mod_remove_post[] = "移除文章";
const char bof_str_mod_remove_badpost[] = "退回文章";
const char bof_str_mod_remove_posts[] = "移除文章 (%d 篇)";
const char bof_str_mod_remove_post_range[] = "範圍移除文章";
const char bof_str_mod_restore_post[] = "還原文章";
const char bof_str_mod_hide_post[] = "隱藏文章";
const char bof_str_mod_unhide_post[] = "解除隱藏文章";
const char bof_str_mod_mask_post[] = "刪除文章特定文字";
const char bof_str_mod_lock_post[] = "鎖定文章(停止回應)";
const char bof_str_mod_unlock_post[] = "解除鎖定(開放回應)";
const char bof_str_mod_mark_suspicious[] = "標記待查證";
const char bof_str_mod_unmark_suspicious[] = "解除待查證";
const char bof_str_mod_reset_post_score[] = "推薦值 (%d) 歸零";
const char bof_str_mod_force_comment[] = "禁止" COMMENT_STR "時強制" COMMENT_STR;
const char bof_str_mod_remove_comment[] = "移除" COMMENT_STR " (%s)";
const char bof_str_mod_remove_comments[] = "移除" COMMENT_STR " (%d 則)";
const char bof_str_mod_restore_comment[] = "恢復" COMMENT_STR " (%s)";
// The mute history of a board is found by these two, up to the first %, and
// nest.svc imports them.
const char bof_str_mod_ban[] = "暫停發言: %s %d天";
const char bof_str_mod_unban[] = "開放發言: %s 原剩%d天";
const char bof_str_mod_create_poll[] = "舉辦投票";
const char bof_str_mod_close_poll[] = "提早開票";
const char bof_str_mod_remove_poll[] = "取消投票";
const char bof_str_mod_remove_polls[] = "取消所有投票 (%d 個)";
const char bof_str_mod_create_lottery[] = "舉辦樂透";
const char bof_str_mod_close_lottery[] = "樂透截止投注";
const char bof_str_mod_draw_lottery[] = "樂透開獎";
const char bof_str_mod_resume_lottery[] = "恢復未完成的樂透開獎";
const char bof_str_mod_end_lottery[] = "結束無法開獎的樂透";
const char bof_str_mod_unlock_lottery[] = "樂透解卡";

const char bof_str_role_moderator[] = "板主";
const char bof_str_role_group_lead[] = "群組長";
const char bof_str_role_group_op[] = "小組長";
const char bof_str_role_board_admin[] = "看板總管";
const char bof_str_role_sysop[] = "站長";
const char bof_str_role_staff[] = "管理人員";

const char bof_str_site_name[] = BBSNAME;
const char bof_str_post_author[] = STR_AUTHOR1;
const char bof_str_post_author_mail[] = STR_AUTHOR2;
const char bof_str_post_board[] = STR_POST1;
const char bof_str_post_title[] = STR_POST_TITLE;
const char bof_str_post_time[] = STR_POST_TIME;
const char bof_str_post_origin[] = STR_POST_ORIGIN;
const char bof_str_post_from[] = STR_POST_FROM;
const char bof_str_post_url[] = URL_DISPLAYNAME;
const char bof_str_post_mark[] = STR_POST_MARK;
const char bof_str_ref_mark[] = STR_REF_MARK;
const char bof_str_announce[] = TN_ANNOUNCE;

const char bof_str_deleted_title[] = STR_SAFEDEL_TITLE;
const char bof_str_removed_title[] = STR_SAFEREMOVE_TITLE;
const char bof_str_recycle_bin[] = RECYCLE_BIN_OWNER;
const char bof_str_delete_reason[] = "刪除原因";
const char bof_str_hidden_body[] = "※ 本文已被隱藏，無法檢視內容。";

const char bof_str_comment_push[] = "推";
const char bof_str_comment_boo[] = "噓";
const char bof_str_comment_arrow[] = "→";
const char bof_str_comment_removed[] = " 移除 ";
const char bof_str_comment_removed_old[] = " 刪除 ";
const char bof_str_comment_removed_of[] = " 的推文: ";

const char bof_str_masked_line[] = "[部份違規文字已刪除]";

const char bof_str_note_comment_removed[] = "移除推文: %s %s理由: %s\n推文內容: %s: %s\n";
const char bof_str_note_comments_removed[] = "移除推文: %s %s理由: %s\n共 %d 則\n";
const char bof_str_note_comment_edited[] = "修改推文: %s %s\n原推文: %s: %s\n";
const char bof_str_note_masked[] = "%s 於 %s 刪除部份違規文字,原因: %s\n";
const char bof_str_note_mask_pattern[] = "違規文字樣式: %s\n";
const char bof_str_note_score_reset[] = "%s 於 %s 將推薦值歸零\n";

const char bof_str_item[] = "項目";
const char bof_str_modlog_lquote[] = "「";
const char bof_str_modlog_rquote[] = "」";
const char bof_str_modlog_edited[] = "編輯管理紀錄";
const char bof_str_by[] = "執行";
const char bof_str_why[] = "理由";
const char bof_str_reason[] = "原因";
const char bof_str_post[] = "文章";
const char bof_str_title[] = "標題";
const char bof_str_comment[] = COMMENT_STR;
const char bof_str_poll[] = "投票";
const char bof_str_votes[] = "票";
const char bof_str_moderators[] = "板主";
const char bof_str_moderator_notes[] = "彩蛋";
const char bof_str_ellipsis[] = "…";

void
bbs_format_policelog_utf8(char *title, size_t tsz, char *body, size_t bsz,
                          const char *user, const char *from,
                          const char *bname, const char *atitle,
                          const char *action, const char *reason, int toggle)
{
    const char *state = toggle ? "開啟" : "關閉";
    snprintf(title, tsz, "[%s][%s] %s by %s", action, state, bname, user);
    snprintf(body, bsz, "%s (%s) %s %s 看板 %s 功能\n原因 : %s\n%s%s\n\n",
             user, from ? from : "", state, bname, action,
             reason ? reason : "", atitle ? "文章標題 : " : "",
             atitle ? atitle : "");
}
