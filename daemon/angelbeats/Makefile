SRCROOT=	../..
include $(SRCROOT)/pttbbs.mk

PROGRAMS=	angelbeats abc
UTILDIR=	$(SRCROOT)/util
UTILOBJ=	$(UTILDIR)/$(OBJDIR)/util_var.o

LDLIBS:=$(SRCROOT)/common/bbs/libcmbbs.a \
	$(SRCROOT)/common/sys/libcmsys.a \
	$(SRCROOT)/common/osdep/libosdep.a \
	-levent $(LDLIBS)

.PHONY: all clean install

all:	${PROGRAMS}

angelbeats: $(OBJDIR)/angelbeats.o
	${CC} ${CFLAGS} ${LDFLAGS} -o $@ $^ $(UTILOBJ) $(LDLIBS)

abc: $(OBJDIR)/abc.o
	${CC} ${CFLAGS} ${LDFLAGS} -o $@ $^ $(UTILOBJ) $(LDLIBS)

install: $(PROGRAMS)
	install -d $(BBSHOME)/bin/
	install -c -m 755 $(PROGRAMS) $(BBSHOME)/bin/
	mv -f $(BBSHOME)/bin/angelbeats $(BBSHOME)/bin/angelbeats.`date '+%Y%m%d%H%M'`
	ln -sv $(BBSHOME)/bin/angelbeats.`date '+%Y%m%d%H%M'` $(BBSHOME)/bin/angelbeats

clean:
	rm -rf *~ ${PROGRAMS} $(CLEANOBJS)

-include $(DEPFILES)
