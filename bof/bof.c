/*
 * bof.c - Birds Of Feather: common parts.
 *
 * Copyright (c) 2026 Hung-Te Lin (piaip) <hungte@gmail.com>
 * SPDX-License-Identifier: MIT
 */

#include "bof.h"

static const char *const bof_error_names[BOF_ERR_MAX] = {
    [BOF_OK] = "ok",
    [BOF_ERR_UNKNOWN] = "unknown",
    [BOF_ERR_INVALID_BODY_FIELD] = "invalid_body_field",
    [BOF_ERR_NOT_FOUND] = "not_found",
    [BOF_ERR_COULDNT_FIND_COMMUNITY] = "couldnt_find_community",
    [BOF_ERR_COULDNT_FIND_POST] = "couldnt_find_post",
    [BOF_ERR_COULDNT_FIND_COMMENT] = "couldnt_find_comment",
    [BOF_ERR_COULDNT_UPDATE_POST] = "couldnt_update_post",
    [BOF_ERR_NOT_A_MODERATOR] = "not_a_moderator",
    [BOF_ERR_NO_POST_EDIT_ALLOWED] = "no_post_edit_allowed",
    [BOF_ERR_LOCKED] = "locked",
    [BOF_ERR_COULDNT_CREATE_POST] = "couldnt_create_post",
    [BOF_ERR_COULDNT_CREATE_COMMENT] = "couldnt_create_comment",
    [BOF_ERR_BBS_READ_ONLY] = "bbs_read_only",
    [BOF_ERR_COULDNT_UPDATE_COMMENT] = "couldnt_update_comment",
    [BOF_ERR_BBS_STORAGE_NOT_SUPPORTED] = "bbs_storage_not_supported",
    [BOF_ERR_NO_COMMENT_EDIT_ALLOWED] = "no_comment_edit_allowed",
    [BOF_ERR_COULDNT_CREATE_REPORT] = "couldnt_create_report",
    [BOF_ERR_BBS_ALREADY_REPORTED] = "bbs_already_reported",
    [BOF_ERR_COULDNT_RESOLVE_REPORT] = "couldnt_resolve_report",
    [BOF_ERR_RATE_LIMITED] = "rate_limit_error",
    [BOF_ERR_COULDNT_FIND_PERSON] = "couldnt_find_person",
    [BOF_ERR_BANNED_FROM_COMMUNITY] = "banned_from_community",
    [BOF_ERR_BBS_NOT_ALLOWED] = "bbs_not_allowed",
    [BOF_ERR_NOT_AN_ADMIN] = "not_an_admin",
    [BOF_ERR_COULDNT_UPDATE_COMMUNITY] = "couldnt_update_community",
    [BOF_ERR_BBS_POST_TOO_LARGE] = "bbs_post_too_large",
    [BOF_ERR_BBS_ALREADY_CROSSPOSTED] = "bbs_already_crossposted",
    [BOF_ERR_BBS_CROSSPOST_BACK_TO_ORIGIN] = "bbs_crosspost_back_to_origin",
    [BOF_ERR_BBS_CROSSPOST_PERSON_LIMIT] = "bbs_crosspost_person_limit",
    [BOF_ERR_BBS_CROSSPOST_POST_LIMIT] = "bbs_crosspost_post_limit",
    [BOF_ERR_BBS_COMMUNITY_LOCKED] = "bbs_community_locked",
    [BOF_ERR_COULDNT_FIND_PRIVATE_MESSAGE] = "couldnt_find_private_message",
    [BOF_ERR_COULDNT_CREATE_PRIVATE_MESSAGE] = "couldnt_create_private_message",
    [BOF_ERR_COULDNT_UPDATE_PRIVATE_MESSAGE] = "couldnt_update_private_message",
    [BOF_ERR_BBS_MAILBOX_LOCKED] = "bbs_mailbox_locked",
    [BOF_ERR_COMMUNITY_ALREADY_EXISTS] = "community_already_exists",
    [BOF_ERR_COULDNT_UPDATE_USER] = "couldnt_update_user",
    [BOF_ERR_BBS_LINK_ALREADY_EXISTS] = "bbs_link_already_exists",
    [BOF_ERR_USER_ALREADY_EXISTS] = "user_already_exists",
    [BOF_ERR_BBS_REGISTRATION_LIMIT] = "bbs_registration_limit",
    [BOF_ERR_BBS_TOO_MANY_USERS] = "bbs_too_many_users",
    [BOF_ERR_EMAIL_ALREADY_EXISTS] = "email_already_exists",
    [BOF_ERR_BBS_EMAIL_BLOCKED] = "bbs_email_blocked",
    [BOF_ERR_BBS_MAIL_QUOTA_EXCEEDED] = "bbs_mail_quota_exceeded",
    [BOF_ERR_INCORRECT_LOGIN] = "incorrect_login",
    [BOF_ERR_PASSWORDS_DONT_MATCH] = "passwords_dont_match",
    [BOF_ERR_INCORRECT_TOTP_TOKEN] = "incorrect_totp_token",
    [BOF_ERR_BBS_NO_2FA] = "bbs_no_2fa",
    [BOF_ERR_BBS_PERSON_UNAVAILABLE] = "bbs_person_unavailable",
    [BOF_ERR_BBS_BOF_UNAVAILABLE] = "bbs_bof_unavailable",
    [BOF_ERR_BBS_RECIPIENT_REJECTED] = "bbs_recipient_rejected",
    [BOF_ERR_BBS_MAILBOX_FULL] = "bbs_mailbox_full",
    [BOF_ERR_BBS_INSUFFICIENT_MONEY] = "bbs_insufficient_money",
};

const char *
bof_error_name(bof_error_t err)
{
    if (err < 0 || err >= BOF_ERR_MAX || !bof_error_names[err])
        return "unknown";
    return bof_error_names[err];
}
