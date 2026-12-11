SRCROOT ?= ..
include $(SRCROOT)/pttbbs.mk

SCRIPT_DIR := $(SRCROOT)/mk

#######################################################################
# common modules
#######################################################################

PROG      := mbbsd
COREOBJS  := bbs.o gem.o read.o board.o readmarks.o mail.o record.o fav.o \
	     livepost.o
ABUSEOBJS := captcha.o contentcheck.o
ACCOBJS   := user.o acl.o register.o passwd.o emaildb.o
NETOBJS   := mbbsd.o io.o term.o telnet.o ipc.o
TALKOBJS  := friend.o talk.o ccw.o wmsg.o
UTILOBJS  := stuff.o kaede.o convert.o name.o syspost.o cache.o cal.o tag.o \
	     site.o
UIOBJS    := menu.o vtuikit.o psb.o vform.o
PAGEROBJS := more.o pmore.o
PLUGOBJS  := ordersong.o angel.o
CHESSOBJS := chess.o chc.o chc_tab.o ch_gomo.o
GAMEOBJS  := lottery.o

OBJS := admin.o uquery.o assess.o edit.o xyz.o var.o poll.o petition.o comments.o post.o \
	$(COREOBJS) $(ABUSEOBJS) $(ACCOBJS) $(NETOBJS) $(TALKOBJS) $(UTILOBJS) \
	$(UIOBJS) $(PAGEROBJS) $(PLUGOBJS) \
	$(CHESSOBJS) $(GAMEOBJS)

ifneq ($(wildcard site),)
CFLAGS += -Isite
SITE_SRCS := $(wildcard site/*.c)
SITE_OBJS := $(SITE_SRCS:.c=.o)
OBJS += $(SITE_OBJS)
# A site may only define hooks (declared in proto.h) and static functions,
# so a misspelled or renamed hook fails instead of being silently ignored.
$(addprefix $(OBJDIR)/,$(SITE_OBJS)): CFLAGS += -Werror=missing-prototypes
endif

# reduce .bss align overhead
ifndef DEBUG
ifneq ($(OSTYPE),Darwin)
LDFLAGS += -Wl,--sort-common
endif
endif

#######################################################################
# common libraries
#######################################################################

LDFLAGS += -L$(SRCROOT)/bof -L$(SRCROOT)/common/bbs -L$(SRCROOT)/common/sys \
	   -L$(SRCROOT)/common/osdep
LDLIBS  := -lbof -lcmbbs -lcmsys -losdep $(LDLIBS)

ifdef WITH_OUTRPT
CFLAGS += -DDBG_OUTRPT
endif

#######################################################################
# conditional configurations and optional modules
#######################################################################

USE_BBSLUA := $(call DEF_CHECK,USE_BBSLUA)
USE_PFTERM := $(call DEF_CHECK,USE_PFTERM)
USE_NIOS   := $(call DEF_CHECK,USE_NIOS)

ifneq ($(USE_BBSLUA),)
ifeq ($(OSTYPE),FreeBSD)
LUA_PKG_NAME ?= lua-5.1
LDLIBS       += -Wl,--no-as-needed
else
LUA_PKG_NAME ?= lua5.1
endif
LUA_CFLAGS := $(shell (pkg-config --cflags $(LUA_PKG_NAME) || true) 2>/dev/null)
LUA_LIBS   := $(shell (pkg-config --libs $(LUA_PKG_NAME) || true) 2>/dev/null)
CFLAGS     += $(LUA_CFLAGS)
LDLIBS     += $(LUA_LIBS)
OBJS       += bbslua.o bbsluaext.o
endif

ifneq ($(USE_PFTERM),)
OBJS += pfterm.o
else
OBJS += screen.o
endif

ifneq ($(USE_NIOS),)
OBJS += nios.o
else
OBJS += igetch.o
endif

ifneq ($(USE_MBBSD_CXX),)
CXXFLAGS += -std=c++17 -I$(SRCROOT)/common/fbs
LDLIBS   += -lstdc++
OBJS     += recover.o register_sms.o \
	    verifydb.o verifydb_info.o verifydb_search.o
endif

TEST_PROGS = test_pfterm test_mime test_wrap

OBJS := $(addprefix $(OBJDIR)/,$(OBJS))

#######################################################################
# variables
#######################################################################

DATETIME := $(shell date '+%Y%m%d%H%M')

#######################################################################
# Make Rules
#######################################################################

.PHONY: all ctags test install clean

all: $(PROG)

# The libraries it links, so that it is linked again when one changes.
LIB_DEPS := $(SRCROOT)/bof/libbof.a \
	    $(SRCROOT)/common/bbs/libcmbbs.a \
	    $(SRCROOT)/common/sys/libcmsys.a \
	    $(SRCROOT)/common/osdep/libosdep.a

$(PROG): $(OBJDIR)/testsz $(OBJS) $(SRCROOT)/util/newvers.sh $(LIB_DEPS)
	sh $(SRCROOT)/util/newvers.sh
	@printf "\033[0;1;32m"
	@[ -z "$(DEBUG)" ] || printf "\033[31m+DEBUG \033[32m"
	@[ -z "$(USE_BBSLUA)" ] || printf "+BBSLUA "
	@[ -z "$(USE_PFTERM)" ] || printf "+PFTERM "
	@[ -z "$(USE_NIOS)" ] || printf "+NIOS "
	@[ -z "$(USE_MBBSD_CXX)" ] || printf "+CXX "
	@printf "\033[m"
	$(CC) vers.c -o $(PROG) $(OBJS) $(LDFLAGS) $(LDLIBS)

$(OBJDIR)/testsz: $(OBJDIR)/testsz.o
	$(CC) $(CFLAGS) $< -o $@ $(LDFLAGS) $(LDLIBS)
	@printf "\033[0;1;33mChecking configuration data sizes...\033[m\n"
	@$(OBJDIR)/testsz
	@printf "\033[0;1;32mData size configuration OK\033[m\n"

$(filter-out test_pfterm,$(TEST_PROGS)): test_%: $(OBJDIR)/test_%.o
	$(CC) $(CFLAGS) $^ -o $@ $(LDFLAGS) $(LDLIBS)
	@./$@

test_pfterm: $(OBJDIR)/test_pfterm_url.o $(OBJDIR)/pfterm.o
	$(CC) $(CFLAGS) $^ -o test_pfterm $(LDFLAGS) $(LDLIBS)
	@./$@

ctags:
	ctags *.c $(SRCROOT)/include/*.h $(SRCROOT)/bof/include/*.h $(SRCROOT)/common/sys/*.c $(SRCROOT)/common/bbs/*.c

test: $(PROG)
	killall -TERM testmbbsd || true
	sleep 1
	killall -9 testmbbsd || true
	cp mbbsd testmbbsd
	./testmbbsd -d -p9000
	rm -f testmbbsd

install: $(PROG)
	install -d $(BBSHOME)/bin/
	install -s $(PROG) $(BBSHOME)/bin/mbbsd.$(DATETIME)
	objcopy --only-keep-debug --compress-debug-sections $(PROG) $(BBSHOME)/bin/mbbsd.$(DATETIME).debug
	@(cd $(BBSHOME)/bin && \
	  objcopy --add-gnu-debuglink=mbbsd.$(DATETIME).debug mbbsd.$(DATETIME) && \
	  ln -sfv mbbsd.$(DATETIME) $(BBSHOME)/bin/mbbsd)
	# Track incremental builds, avoid pushing experimental changes accidentally.
	@[ -x "$(SCRIPT_DIR)/mkdiff" ] && $(SCRIPT_DIR)/mkdiff $(SRCROOT)/diff

clean:
	rm -rf $(CLEANOBJS) $(PROG) vers.c $(TEST_PROGS) testsz

-include $(DEPFILES)
