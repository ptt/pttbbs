SRCROOT=	../..
include $(SRCROOT)/pttbbs.mk

PROGS=          regmaild
PROGRAMS=	regmaild regmailc initemaildb
UTILDIR=	$(SRCROOT)/util
UTILOBJ=	$(UTILDIR)/$(OBJDIR)/util_var.o

LDLIBS+=$(SRCROOT)/common/bbs/libcmbbs.a \
	$(SRCROOT)/common/sys/libcmsys.a \
	$(SRCROOT)/common/osdep/libosdep.a \
	-levent \
	-lsqlite3 \
	-lstdc++

CXXFLAGS+=-std=c++17 \
	  -I$(SRCROOT)/common/fbs

.PHONY: all clean install

all:	${PROGRAMS}

regmaild: $(OBJDIR)/regmaild.o $(OBJDIR)/verifydb_handler.o
	${CC} ${CFLAGS} ${LDFLAGS} -o $@ $^ $(UTILOBJ) $(LDLIBS)

regmailc: $(OBJDIR)/regmailc.o $(OBJDIR)/verifydb_client.o
	${CC} ${CFLAGS} ${LDFLAGS} -o $@ $^ $(LDLIBS)

install: $(PROGS)
	install -d $(BBSHOME)/bin/
	install -c -m 755 $(PROGS) $(BBSHOME)/bin/

$(OBJDIR)/initemaildb.o: regmaild.c
	@mkdir -p $(@D)
	$(CC) -DINIT_MAIN $(CFLAGS) -c $< -o $@

initemaildb: $(OBJDIR)/initemaildb.o
	$(CC) $(CFLAGS) $(LDFLAGS) -o $@ $< $(LDLIBS)

clean:
	rm -rf ${PROGRAMS} $(CLEANOBJS)

-include $(DEPFILES)
