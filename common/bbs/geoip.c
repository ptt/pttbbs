// The client of geoip.svc, see geoip_svc.h.

#include "bbs.h"
#include "geoip_svc.h"
#include "svcmsg.h"

// Logins and posts go on without an answer.
#define GEOIP_TIMEOUT_MS (200)

static void
take(const svcmsg_t *m, const char *key, char *out, size_t sz)
{
    const char *v = svcmsg_get(m, key, NULL);

    strlcpy(out, v ? v : "", sz);
    utf8_safe_trim(out);
}

int
geoip_svc_lookup(const char *ip, char *place, size_t place_sz, char *country,
                 size_t country_sz)
{
    svcmsg_t m = { 0 }, reply;

    *place = *country = 0;
    if (!IS_ENABLED(CONFIG_GEOIP_SVC) || !ip || !*ip)
        return -1;
    svcmsg_add_str(&m, "ip", ip);
    if (svcmsg_ask(GET_SVC_SOCKET(geoip), "LOOKUP", &m, &reply, NULL,
                   GEOIP_TIMEOUT_MS) < 0)
        return -1;
    take(&reply, "place", place, place_sz);
    take(&reply, "country", country, country_sz);
    svcmsg_free(&reply);
    return 0;
}

char *
geoip_svc_from(char *buf, size_t sz, const char *ip)
{
    char place[STRLEN], country[STRLEN];

    geoip_svc_lookup(ip, place, sizeof(place), country, sizeof(country));
    if (*country)
        snprintf(buf, sz, "%s (%s)", ip, country);
    else
        strlcpy(buf, ip ? ip : "", sz);
    return buf;
}
