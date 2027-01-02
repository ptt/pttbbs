#ifndef INCLUDE_GEOIP_SVC_H
#define INCLUDE_GEOIP_SVC_H

// geoip.svc (service/geoip): where an address is. Everything here is in
// UTF-8. Without the service (or with CONFIG_GEOIP_SVC disabled) nothing is
// known; it is never waited for long.

#include <stddef.h>

// The name the site has for the network of ip (¬G¶m), and the country; "" for
// what is not known. Returns 0, or -1 if it did not answer.
int geoip_svc_lookup(const char *ip, char *place, size_t place_sz,
                     char *country, size_t country_sz);

// ip and its country, if known, as posts tell where they are from:
// "1.2.3.4 (country)". Returns buf.
char *geoip_svc_from(char *buf, size_t sz, const char *ip);

#endif
