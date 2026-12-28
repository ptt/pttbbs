#ifndef INCLUDE_STRUCT_H
#define INCLUDE_STRUCT_H

// What the files and SHM have is in bof; here is what only the screens use.
#include "struct.h"
#include "common.h"

#if IS_ENABLED(CONFIG_CONST_CUSER)
// const userec_t  cuser;
# define cuser_ref   ((const userec_t*)&pwcuser)
# define cuser	    (*cuser_ref)
#else
# define cuser_ref   (&cuser)
# define cuser	     pwcuser
#endif

// Who runs all boards.
#define IS_BOARD_ADMIN()        (user_may(BOF_CAN_CREATE_COMMUNITY))
#define CBRD_IS_BM()            ((currmode & MODE_BM) || IS_BOARD_ADMIN())
#define CBRD_IS_GROUP_OP()      ((currmode & MODE_GROUP_OP) || IS_BOARD_ADMIN())
#define CBRD_IS_GROUP_LEAD()    ((currmode & MODE_GROUP_LEAD) || IS_BOARD_ADMIN())

// Prefix of str_reply and str_forward usually needs longer.
// In artitlcle list, the normal length is (80-34)=46.
#define DISP_TTLEN  46

#define FAVMAX   1024		  /* Max boards of Myfavorite */
#define FAVGMAX    32             /* Max groups of Myfavorite */
#define FAVGSLEN    8		  /* Max Length of Description String */

/* values of msgque_t::msgmode */
#define MSGMODE_TALK      0
#define MSGMODE_WRITE     1
#define MSGMODE_FROMANGEL 2
#define MSGMODE_TOANGEL   3
#define MSGMODE_ALOHA     4

typedef struct msgque_t {
    pid_t   pid;
    char    userid[IDLEN + 1];
    char    msgmode;
    char    last_call_in[76];
    int     uslot;
} msgque_t;

/* What scr_dump() saved and scr_restore() puts back and frees. A capability
 * for the analysis (thread_safety_analysis.h), so a backup restored twice
 * (a double free) or not at all (a leak) on some path doesn't compile. */
typedef struct TSA_CAPABILITY("screen backup") {
    int row, col;
    int y, x;
    int roll;	// for scrolling
    void *raw_memory;
} screen_backup_t;

// menu_t 其實是 gmenu_t (deprecated), 精華區專用 menu
typedef struct menu_t {
    int     num, page, now, level, bid;
    int     header_size;
    fileheader_t   *header;
    const char     *path;
    struct  menu_t *next;
    char    mtitle[STRLEN];
    int     depth;
} menu_t;

#define SORT_BY_ID    0
#define SORT_BY_CLASS 1
#define SORT_BY_STAT  1
#define SORT_BY_IDLE  2
#define SORT_BY_FROM  3
#define SORT_BY_FIVE  4
#define SORT_BY_SEX   5

typedef struct keeploc_t {
    unsigned int hashkey;
    int     top_ln;
    int     crs_ln;
} keeploc_t;

typedef struct {
    unsigned short oldlen;                /* previous line length */
    unsigned short len;                   /* current length of line */
    unsigned short smod;                  /* start of modified data */
    unsigned short emod;                  /* end of modified data */
    unsigned short sso;                   /* start stand out */
    unsigned short eso;                   /* end stand out */
    unsigned char mode;                  /* status of line, as far as update */
    /* data 必需是最後一個欄位, see screen_backup() */
    unsigned char data[ANSILINELEN + 1];
} screenline_t;

typedef struct {
    int r, c;
} rc_t;

/*
 * signature information
 */
typedef struct
{
    int total;		/* total sig files found */
    int max;		/* max number of available sig */
    int show_start;	/* by which page to start display */
    int show_max;	/* max covered range in last display */
} SigInfo;

#endif
