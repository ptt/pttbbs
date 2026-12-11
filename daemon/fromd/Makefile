SRCROOT=	../..
include $(SRCROOT)/pttbbs.mk

PROGRAMS=	fromd fromc

LDLIBS+=$(SRCROOT)/common/sys/libcmsys.a \
	$(SRCROOT)/common/osdep/libosdep.a

FROMD_LDFLAGS = -levent

ifeq (${ENABLE_MAXMIND_DB},y)
CFLAGS += -DFROMD_USE_MAXMIND_DB
FROMD_LDFLAGS += -lmaxminddb
endif
ifeq (${ENABLE_GEOIP_DB},y)
CFLAGS += -DFROMD_USE_GEOIP_DB
FROMD_LDFLAGS += -lGeoIP
endif

.PHONY: all clean

all:	${PROGRAMS}

fromd: $(addprefix $(OBJDIR)/,fromd.o ip_desc_db.o country_names.o)
	${CC} ${CFLAGS} ${LDFLAGS} -o $@ $^ $(LDLIBS) $(FROMD_LDFLAGS)

fromc: $(OBJDIR)/fromc.o
	${CC} ${CFLAGS} ${LDFLAGS} -o $@ $^ $(LDLIBS)

clean:
	rm -rf *~ ${PROGRAMS} $(CLEANOBJS)

-include $(DEPFILES)
