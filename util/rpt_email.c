#define _UTIL_C_
#include "bbs.h"

#include <ctype.h>

typedef struct {
    char *domain;
    size_t nr_reg;
    size_t nr_recent_reg;
    time_t first_reg;
} domain_info_t;

typedef struct {
    int recent_days;
    time_t current_time;
    domain_info_t *buckets;
    size_t cap;
    size_t len;
} checker_t;

static uint64_t
hash_str(const char *s)
{
    uint64_t h = 14695981039346656037ULL;
    for (; *s; s++) {
        h ^= (unsigned char)*s;
        h *= 1099511628211ULL;
    }
    return h;
}

static void
rehash(checker_t *c, size_t new_cap)
{
    domain_info_t *nb = calloc(new_cap, sizeof(*nb));
    assert(nb);
    size_t mask = new_cap - 1;
    for (size_t i = 0; i < c->cap; i++) {
        if (!c->buckets[i].domain)
            continue;
        size_t idx = (size_t)(hash_str(c->buckets[i].domain) & mask);
        while (nb[idx].domain)
            idx = (idx + 1) & mask;
        nb[idx] = c->buckets[i];
    }
    free(c->buckets);
    c->buckets = nb;
    c->cap = new_cap;
}

static domain_info_t *
get_or_insert(checker_t *c, const char *domain)
{
    if ((c->len + 1) * 10 >= c->cap * 7)
        rehash(c, c->cap ? c->cap * 2 : 1024);
    size_t mask = c->cap - 1;
    size_t idx = (size_t)(hash_str(domain) & mask);
    while (c->buckets[idx].domain) {
        if (strcmp(c->buckets[idx].domain, domain) == 0)
            return &c->buckets[idx];
        idx = (idx + 1) & mask;
    }
    c->buckets[idx].domain = strdup(domain);
    assert(c->buckets[idx].domain);
    c->len++;
    return &c->buckets[idx];
}

static bool
is_recent(const checker_t *c, time_t t)
{
    return c->current_time - t <= (time_t)86400 * c->recent_days;
}

static int
cmp_domain(const void *pa, const void *pb)
{
    const domain_info_t *a = *(const domain_info_t *const *)pa;
    const domain_info_t *b = *(const domain_info_t *const *)pb;
    if (a->nr_recent_reg != b->nr_recent_reg)
        return a->nr_recent_reg < b->nr_recent_reg ? -1 : 1;
    return strcmp(a->domain, b->domain);
}

static void
print_domain_info(const domain_info_t *d)
{
    printf("%zu\t%zu\t%s\t  %s\n", d->nr_recent_reg, d->nr_reg,
           Cdate(d->first_reg), d->domain);
}

static void
print_header(const checker_t *c, const char *title)
{
    printf("\n");
    printf("===========================================================\n");
    printf("%s (%d 日內)\n", title, c->recent_days);
    printf("===========================================================\n");
    printf("最近\t全部\t首次認證日期\t\t  網域名稱\n");
    printf("===========================================================\n");
}

static void
print_report(const checker_t *c)
{
    domain_info_t **list = malloc(sizeof(*list) * (c->len ? c->len : 1));
    assert(list);
    size_t n = 0;
    for (size_t i = 0; i < c->cap; i++)
        if (c->buckets[i].domain)
            list[n++] = &c->buckets[i];
    qsort(list, n, sizeof(*list), cmp_domain);

    printf("報表產生日期: %s\n", Cdate(c->current_time));
    printf("\n[欄位說明]\n"
           "最近: 最近 %d 日認證次數\n"
           "全部: 總計的信箱認證帳號數量\n"
           "首次認證日期: 最早使用該網域信箱認證的日期\n",
           c->recent_days);

    print_header(c, "新出現信箱網域名稱列表");
    for (size_t i = 0; i < n; i++)
        if (is_recent(c, list[i]->first_reg))
            print_domain_info(list[i]);

    print_header(c, "信箱網域名稱統計");
    for (size_t i = 0; i < n; i++)
        if (list[i]->nr_recent_reg > 0)
            print_domain_info(list[i]);

    free(list);
}

static int
check_user(void *data, int n GCC_UNUSED, userec_t *u)
{
    checker_t *c = data;
    if (!u->userid[0] || !(u->userlevel & PERM_ACCEPTED))
        return 0;

    const char *p = strchr(u->email, '@');
    if (!p || !p[1])
        return 0;

    const char *reg = strcasestr(u->justify, "<e-mail>: ");
    if (!reg)
        return 0;
    struct tm tm = {0};
    tm.tm_isdst = -1;
    if (!strptime(reg + 10, "%m/%d/%Y %T", &tm))
        return 0;
    time_t reg_time = mktime(&tm);
    if (reg_time < 0)
        return 0;

    char domain[sizeof(u->email)];
    size_t i = 0;
    for (p++; *p && i + 1 < sizeof(domain); p++)
        domain[i++] = (char)tolower((unsigned char)*p);
    domain[i] = '\0';

    domain_info_t *d = get_or_insert(c, domain);
    if (d->first_reg <= 0 || reg_time < d->first_reg)
        d->first_reg = reg_time;
    if (is_recent(c, reg_time))
        d->nr_recent_reg++;
    d->nr_reg++;
    return 0;
}

int
main(int argc GCC_UNUSED, char **argv GCC_UNUSED)
{
    checker_t c = { .recent_days = 14, .current_time = time(NULL) };
    now = time(NULL);
    chdir(BBSHOME);
    attach_SHM();
    require_person_svc();

    passwd_fast_apply(&c, check_user);
    print_report(&c);

    for (size_t i = 0; i < c.cap; i++)
        free(c.buckets[i].domain);
    free(c.buckets);
    return 0;
}
