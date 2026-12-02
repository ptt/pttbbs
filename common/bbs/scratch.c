// Scratch files of a process: tmp/<pid>/, removed when it exits
// (scratch_cleanup()) and, for processes gone without it, when the BBS
// starts (scratch_purge(), from shmctl init). tmp/ is best a tmpfs; its
// tmp/svc/<service>/ (svc_tmp_path()) are services', not purged. Nothing
// else goes in tmp/: what is kept goes to purged/, caches to cache/.

#include "bbs.h"

static char dir[32];
static pid_t dir_pid;

const char *
scratch_dir(void)
{
    pid_t pid = getpid();
    // A forked child gets its own.
    if (dir_pid != pid) {
        snprintf(dir, sizeof(dir), DIR_SCRATCH "/%d", (int)pid);
        dir_pid = pid;
    }
    // Every time: cheap, and the directory may be gone (scratch_purge()).
    Mkdir(DIR_SCRATCH);
    Mkdir(dir);
    return dir;
}

void
scratch_path(char *buf, size_t sz, const char *name)
{
    snprintf(buf, sz, "%s/%s", scratch_dir(), name);
}

void
svc_tmp_path(char *buf, size_t sz, const char *name)
{
    Mkdir(DIR_SCRATCH);
    Mkdir(DIR_SVC_TMP);
    snprintf(buf, sz, "%s/%s", DIR_SVC_TMP, name);
}

void
scratch_cleanup(void)
{
    if (dir_pid == getpid())
        RmTree(dir);
}

// The pid a scratch directory is named by, or 0.
static long
pid_of(const char *name)
{
    char *end;
    long pid = strtol(name, &end, 10);
    return (*name && !*end && pid > 0) ? pid : 0;
}

int
scratch_purge(FILE *report)
{
    DIR *d = opendir(DIR_SCRATCH);
    struct dirent *de;
    char path[PATHLEN];
    int n = 0;

    if (!d)
        return Mkdir(DIR_SCRATCH) == 0 ? 0 : -1;
    while ((de = readdir(d))) {
        long pid = pid_of(de->d_name);
        if (!strcmp(de->d_name, ".") || !strcmp(de->d_name, "..") ||
            !strcmp(de->d_name, &DIR_SVC_TMP[sizeof(DIR_SCRATCH)])) // svc
            continue;
        // Not ours (e.g. what was kept in tmp/ before purged/): left as it
        // is, for the operator to move.
        if (!pid) {
            if (report)
                fprintf(report, "tmp/%s: not scratch, kept\n",
                        de->d_name);
            continue;
        }
        if (kill((pid_t)pid, 0) == 0 || errno == EPERM)
            continue;
        snprintf(path, sizeof(path), DIR_SCRATCH "/%s", de->d_name);
        if (RmTree(path) == 0)
            n++;
    }
    closedir(d);
    return n;
}

void
purged_path(char *buf, size_t sz, const char *dir, const char *name)
{
    char top[PATHLEN];
    const char *slash = strchr(dir, '/');

    snprintf(top, sizeof(top), "%.*s", slash ? (int)(slash - dir) : (int)strlen(dir), dir);
    Mkdir(top);
    Mkdir(dir);
    snprintf(buf, sz, "%s/%s", dir, name);
}
