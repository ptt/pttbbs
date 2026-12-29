
#include "cmbbs.h"
#include <assert.h>
#include <string.h>
#include <ctype.h>
#include "bof_site.h"
#include "pttstruct.h"

const bof_site_limits_t bof_site_limits = {
    .actor_name_max_length = IDLEN,
    .max_post_title_length = TTLEN,
    .bbs_community_title_max_length = BTLEN,
    .bbs_post_file_max_length = FNLEN,
    .bbs_email_max_length = EMAILSZ - 1,
};


int 
is_validuserid(const char *id)
{
    int len, i;
    if(id==NULL)
	return 0;
    len = strlen(id);

    if (len < 2 || len>IDLEN)
	return 0;

    if (!isalpha(id[0]))
	return 0;
    for (i = 1; i < len; i++)
	if (!isalnum(id[i]))
	    return 0;
    return 1;
}

