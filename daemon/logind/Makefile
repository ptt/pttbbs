SRCROOT=	../..
include $(SRCROOT)/pttbbs.mk

PROGS=          logind
PROGRAMS=	logind loginc
UTILDIR=	$(SRCROOT)/util
UTILOBJ=	$(UTILDIR)/$(OBJDIR)/util_var.o

LDLIBS+=$(SRCROOT)/common/bbs/libcmbbs.a \
	$(SRCROOT)/common/sys/libcmsys.a \
	$(SRCROOT)/common/osdep/libosdep.a \
	-levent

DATETIME:=	$(shell date '+%Y%m%d%H%M')

.PHONY: all install clean

all:	${PROGRAMS}

$(OBJDIR)/%.o: CFLAGS += -DWORKAROUND_CJKWIDTH=1

logind: $(OBJDIR)/logind.o $(OBJDIR)/convert.o
	${CC} ${CFLAGS} ${LDFLAGS} -o $@ $^ $(UTILOBJ) $(LDLIBS)

loginc: $(OBJDIR)/loginc.o
	${CC} ${CFLAGS} ${LDFLAGS} -o $@ $^ $(LDLIBS)

install: $(PROGS)
	install -d $(BBSHOME)/bin/
	install -s -p $(PROGS) $(BBSHOME)/bin/logind.$(DATETIME)
	objcopy --only-keep-debug --compress-debug-sections $(PROGS) $(BBSHOME)/bin/logind.$(DATETIME).debug
	cd $(BBSHOME)/bin && objcopy --add-gnu-debuglink=logind.$(DATETIME).debug logind.$(DATETIME)
	@ln -sfv logind.$(DATETIME) $(BBSHOME)/bin/logind

clean:
	rm -rf *~ ${PROGRAMS} $(CLEANOBJS)

-include $(DEPFILES)
