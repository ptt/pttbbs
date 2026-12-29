#ifndef _GNU_SOURCE
#define _GNU_SOURCE 1
#endif
#ifndef _XOPEN_SOURCE
#define _XOPEN_SOURCE 500
#endif
#include <stdarg.h>
#include <ftw.h>
#include <stdio.h>
#include <stdlib.h> // random
#include <sys/file.h> // flock
#include <unistd.h>
#include <fcntl.h>
#include <sys/types.h>
#include <sys/stat.h>
#include <limits.h>
#include <strings.h>
#include <dirent.h>
#include <string.h>
#include <sys/wait.h>

#include "cmsys.h"
#include "config.h"


/* ----------------------------------------------------- */
/* 檔案檢查函數：檔案、目錄、屬於                        */
/* ----------------------------------------------------- */


/**
 * 傳回 fname 的 ctime
 * @param fname
 */
time_t
dashc(const char *fname)
{
    struct stat     st;

    if (!stat(fname, &st))
	return st.st_ctime;
    else
	return 0;
}

/**
 * 傳回 fname 是否為 symbolic link
 * @param fname
 */
int
dashl(const char *fname)
{
    struct stat     st;

    return (lstat(fname, &st) == 0 && S_ISLNK(st.st_mode));
}


/* ----------------------------------------------------- */
/* 檔案操作函數：複製、搬移、附加                        */
/* ----------------------------------------------------- */

#define BUFFER_SIZE	8192
int copy_file_to_file(const char *src, const char *dst)
{
    char buf[BUFFER_SIZE];
    int fdr, fdw, len;

    if ((fdr = open(src, O_RDONLY)) < 0)
	return -1;

    if ((fdw = OpenCreate(dst, O_WRONLY | O_TRUNC)) < 0) {
	close(fdr);
	return -1;
    }

    while (1) {
	len = read(fdr, buf, sizeof(buf));
	if (len <= 0)
	    break;
	write(fdw, buf, len);
	if (len < BUFFER_SIZE)
	    break;
    }

    close(fdr);
    close(fdw);
    return 0;
}
#undef BUFFER_SIZE

int copy_file_to_dir(const char *src, const char *dst)
{
    const char *slash = strrchr(src, '/');
    const char *fname = slash ? slash + 1 : src;
    AUTO_STR(buf, "%s/%s", dst, fname);
    return copy_file_to_file(src, buf);
}

int copy_dir_to_dir(const char *src, const char *dst)
{
    DIR *dir;
    struct dirent *entry;
    struct stat st;

    if (stat(dst, &st) < 0)
	if (Mkdir(dst) < 0)
	    return -1;

    if ((dir = opendir(src)) == NULL)
	return -1;

    while ((entry = readdir(dir)) != NULL) {
	if (strcmp(entry->d_name, ".") == 0 ||
	    strcmp(entry->d_name, "..") == 0)
	    continue;
	AUTO_STR(buf, "%s/%s", src, entry->d_name);
	AUTO_STR(buf2, "%s/%s", dst, entry->d_name);
	if (stat(buf, &st) < 0)
	    continue;
	if (S_ISDIR(st.st_mode))
	    Mkdir(buf2);
	copy_file(buf, buf2);
    }

    closedir(dir);
    return 0;
}

/**
 * copy src to dst (recursively)
 * @param src and dst are file or dir
 * @return -1 if failed
 */
int copy_file(const char *src, const char *dst)
{
    struct stat st;

    if (stat(dst, &st) == 0 && S_ISDIR(st.st_mode)) {
	if (stat(src, &st) < 0)
	    return -1;
	
    	if (S_ISDIR(st.st_mode))
	    return copy_dir_to_dir(src, dst);
	else if (S_ISREG(st.st_mode))
	    return copy_file_to_dir(src, dst);
	return -1;
    }
    else if (stat(src, &st) == 0 && S_ISDIR(st.st_mode))
	return copy_dir_to_dir(src, dst);
    return copy_file_to_file(src, dst);
}

#include <signal.h>
#include <errno.h>


int
CopyN(const char *src, const char *dst, int n)
{
    int fi, fo, bytes;
    char buf[8192];

    fi=open(src, O_RDONLY);
    if(fi<0) return -1;

    fo=OpenCreate(dst, O_WRONLY | O_TRUNC);
    if(fo<0) {close(fi); return -1;}

    while(n > 0 && (bytes=read(fi, buf, sizeof(buf)))>0)
    {
	 n -= bytes;
	 if (n < 0)
	     bytes += n;
         write(fo, buf, bytes);
    }
    close(fo);
    close(fi);
    return 0;  
}

/* append data from tail of src (starting point=off) to dst */
int
AppendTail(const char *src, const char *dst, int off)
{
    int fi, fo, bytes;
    char buf[8192];

    fi=open(src, O_RDONLY);
    if(fi<0) return -1;

    fo=OpenCreate(dst, O_WRONLY | O_APPEND);
    if(fo<0) {close(fi); return -1;}
    // flock(dst, LOCK_SH);
    
    if(off > 0)
	lseek(fi, (off_t)off, SEEK_SET);

    while((bytes=read(fi, buf, sizeof(buf)))>0)
    {
         write(fo, buf, bytes);
    }
    // flock(dst, LOCK_UN);
    close(fo);
    close(fi);
    return 0;  
}

/**
 * @param src	file
 * @param dst	file
 * @return 0	if success
 */
int
Link(const char *src, const char *dst)
{
    if (symlink(src, dst) == 0)
       return 0;

    return Copy(src, dst);
}

/**
 * @param src	file
 * @param dst	file
 * @return 0	if success
 */
int
HardLink(const char *src, const char *dst)
{
    if (link(src, dst) == 0)
       return 0;

    return Copy(src, dst);
}


/* ----------------------------------------------------- */
/* 檔案內容處理函數：以「行」為單位                      */
/* ----------------------------------------------------- */

#define LINEBUFSZ (PATH_MAX)
#define STR_SPACE " \t\n\r"


/**
 * 傳回 file 檔的行數
 * @param file
 */
int file_count_line(const char *file)
{
    FILE           *fp;
    int             count = 0;
    char            buf[LINEBUFSZ];

    if ((fp = fopen(file, "r"))) {
	while (fgets(buf, sizeof(buf), fp)) {
	    if (strchr(buf, '\n') == NULL)
		continue;
	    count++;
	}
	fclose(fp);
    }
    return count;
}


/**
 * 將 "$key\n" append 到檔案 file 後端
 * @param file 要被 append 的檔
 * @param key 沒有換行的字串
 * @return 成功傳回 0，失敗傳回 -1。
 */
int file_append_entry(const char *file, const char *key)
{
    if (!key || !*key)
        return -1;

    AUTO_STR(final_str, "%s\n", key);
    return file_append_len(file, final_str, final_str_len);
}

/**
 * Append a multi-line string to a file, prepending each non-empty line with prefix.
 *
 * @param file Destination file path.
 * @param prefix Prefix prepended to each non-empty line (e.g. "  "). If NULL, no prefix.
 * @param string Multi-line string with lines separated by '\n'.
 * @return 0 on success, -1 on failure.
 */
int
file_append_multiline(const char *file, const char *prefix, const char *string)
{
    if (!file || !*file || !string || !*string)
        return 0;

    if (!prefix)
        prefix = "";

    size_t prefix_len = strlen(prefix);
    size_t str_len = strlen(string);
    size_t max_out = str_len + (str_len + 1) * prefix_len + 2;

    autofree char *out = malloc(max_out);
    if (!out)
        return -1;

    size_t out_len = 0;
    const char *p = string;
    while (*p) {
        const char *eol = strchr(p, '\n');
        size_t line_len = eol ? (size_t)(eol - p) : strlen(p);

        size_t trimmed_len = line_len;
        if (trimmed_len > 0 && p[trimmed_len - 1] == '\r')
            trimmed_len--;

        if (trimmed_len > 0) {
            if (prefix_len > 0) {
                memcpy(out + out_len, prefix, prefix_len);
                out_len += prefix_len;
            }
            memcpy(out + out_len, p, trimmed_len);
            out_len += trimmed_len;
            out[out_len++] = '\n';
        }

        if (!eol)
            break;
        p = eol + 1;
    }

    if (out_len == 0)
        return 0;

    out[out_len] = '\0';
    return file_append_len(file, out, out_len);
}


/**
 * 刪除檔案 file 中以 string 開頭的行
 * @param file 要處理的檔案
 * @param string 尋找的 key name
 * @param case_sensitive 是否要處理大小寫
 * @return 成功傳回 0，失敗傳回 -1。
 */
int
file_delete_entry(const char *file, const char *string, int case_sensitive)
{
    // TODO nfp 用 tmpfile() 比較好？ 不過 Rename 會變慢...
    FILE *fp = NULL, *nfp = NULL;
    char fnew[PATH_MAX];
    char buf[LINEBUFSZ + 1];
    int ret = -1, i = 0;
    const size_t toklen = strlen(string);

    if (!toklen)
	return 0;

    do {
	SNPRINTF(fnew, "%s.%3.3X", file,
                 (unsigned int)(arc4random_uniform(0x1000)));
	if (access(fnew, 0) != 0)
	    break;
    } while (i++ < 10); // max tries = 10

    if (access(fnew, 0) == 0) return -1;    // cannot create temp file.

    i = 0;
    if ((fp = fopen(file, "r")) && (nfp = fopen(fnew, "w"))) {
	while (fgets(buf, sizeof(buf), fp))
	{
	    size_t klen = strcspn(buf, STR_SPACE);
	    if (toklen == klen)
	    {
		if (((case_sensitive && strncmp(buf, string, toklen) == 0) ||
		    (!case_sensitive && strncasecmp(buf, string, toklen) == 0)))
		{
		    // found line. skip it.
		    i++;
		    continue;
		}
	    }
	    // other wise, keep the line.
	    fputs(buf, nfp);
            // Fix broken records (ex, deprecated "distinct" files in format
            // "%s\0#%s\n".
            if (*buf && buf[strlen(buf) - 1] != '\n')
                fputc('\n', nfp);
	}
	fclose(nfp); nfp = NULL;
	if (i > 0)
	{
	    if(Rename(fnew, file) < 0)
		ret = -1;
	    else
		ret = 0;
	} else {
	    unlink(fnew);
	    ret = 0;
	}
    }
    if(fp)
	fclose(fp);
    if(nfp)
	fclose(nfp);
    return ret;
}

/**
 * 對每一筆 record 做 func 這件事。
 * @param file
 * @param func 處理每筆 record 的 handler，為一 function pointer。
 *        第一個參數是檔案中的一行，第二個參數為 info。
 * @param info 一個額外的參數。
 */
int file_foreach_entry(const char *file, int (*func)(char *, int), int info)
{
    char line[80];
    FILE *fp;

    if ((fp = fopen(file, "r")) == NULL)
	return -1;

    while (fgets(line, sizeof(line), fp)) {
	(*func)(line, info);
    }

    fclose(fp);
    return 0;
}
