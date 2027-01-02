SRCROOT ?= ..
include $(SRCROOT)/pttbbs.mk

CFLAGS   += -DPTTBBS_UTIL

BBSBASE := $(SRCROOT)/include/var.h

UTIL_OBJS := $(OBJDIR)/util_var.o

END :=

# 下面這些程式, 會被 compile 並且和 $(UTIL_OBJS) 聯結
CPROG_WITH_UTIL := \
	post		poststat	\
	account		deluserfile	\
	expire		broadcast	\
	topusr		\
	check_inactive_bm	\
	mailangel	\
	userlist	\
	angel		lottery		\
	buildir		xchatd		\
	timecap_buildref showuser	\
	redir		setrole 	update_online \
	rpt_perm	rpt_email	rpt_brdlimit	\
	munin		useractive_munin	manscan	\
	fhdr_checker	fix_title	\
	check_moderators	showboard	pollreport	\
	checkgroups	mergedir	\
	$(END)

# 下面這些程式, 會直接被 compile
CPROG_WITHOUT_UTIL := \
	initbbs		merge_board	\
	bbsmail		\
	$(END)

SCRIPT_PROGS := \
	backpasswd.sh	\
	postreport.py	dailybackup.sh	\
	timecap_expire.sh	\
	$(END)

# 下面這些程式會被 install
CPROG_WITH_UTIL_BUILD    := $(foreach p,$(CPROG_WITH_UTIL),$(if $(wildcard $(p).c),$(p)))
CPROG_WITHOUT_UTIL_BUILD := $(foreach p,$(CPROG_WITHOUT_UTIL),$(if $(wildcard $(p).c),$(p)))
SCRIPT_PROGS_BUILD       := $(foreach s,$(SCRIPT_PROGS),$(if $(wildcard $(s)),$(s)))

# The programs in Go, each in a directory of its name (one module: go.mod).
GO_PROGS := rotatelog spam_admin viewdir
GO_BUILT := $(addprefix $(OBJDIR)/go/,$(GO_PROGS))

ABS_SRCROOT := $(shell cd $(SRCROOT) && pwd)
GO_ENV = CC="$(CC)" CGO_LDFLAGS_ALLOW="-Wl,--gc-sections" CGO_CFLAGS="$(CGO_OS_CFLAGS) -I$(ABS_SRCROOT)/include -I$(ABS_SRCROOT)/bof/include -I$(ABS_SRCROOT)/site/include -DBBSHOME=\"$(BBSHOME)\" -DPTT_CGO_DEPS=$(CGO_DEPS_HASH)" CGO_LDFLAGS="-Wl,--gc-sections -L$(ABS_SRCROOT)/common/bbs -lcmbbs -L$(ABS_SRCROOT)/common/sys -lcmsys -L$(ABS_SRCROOT)/common/osdep -losdep"
# With CONFIG_NEST the .DIR of boards is the cache of nest.svc: viewdir sets
# modes through nest.svc (see nestBuild).
GO_LDFLAGS_viewdir := $(if $(call DEF_CHECK,CONFIG_NEST),-X main.nestBuild=YES)

COMPILED_PROGS := $(CPROG_WITH_UTIL_BUILD) $(CPROG_WITHOUT_UTIL_BUILD) shmctl

PROGS := $(COMPILED_PROGS) $(SCRIPT_PROGS_BUILD)

LDLIBS := $(BOF_LIBS) \
	  $(SRCROOT)/common/bbs/libcmbbs.a \
	  $(SRCROOT)/common/sys/libcmsys.a \
	  $(SRCROOT)/common/osdep/libosdep.a \
	  $(LDLIBS)

# The libraries the programs link, so that they are linked again when one
# changes (e.g. bof).
LIB_DEPS := $(SRCROOT)/bof/libbof.a $(SRCROOT)/site/adapter/libbof_files.a \
	    $(SRCROOT)/common/bbs/libcmbbs.a \
	    $(SRCROOT)/common/sys/libcmsys.a \
	    $(SRCROOT)/common/osdep/libosdep.a

$(COMPILED_PROGS): $(LIB_DEPS)

.PHONY: all clean install test bbsctl installbbsctl $(GO_BUILT)

all: $(BBSBASE) $(PROGS) $(GO_BUILT)

# go tells by itself what is out of date.
$(GO_BUILT): $(OBJDIR)/go/%: $(LIB_DEPS)
	$(GO_ENV) go build -ldflags "$(GO_LDFLAGS_$*)" -o $@ ./$*

test:
	$(GO_ENV) go test ./...

$(CPROG_WITH_UTIL_BUILD) shmctl bbsmail: %: $(OBJDIR)/%.o $(UTIL_OBJS)
	$(CC) $(CFLAGS) $(LDFLAGS) -o $@ $< $(UTIL_OBJS) $(LDLIBS)

$(filter-out bbsmail,$(CPROG_WITHOUT_UTIL_BUILD)) bbsctl: %: $(OBJDIR)/%.o
	$(CC) $(CFLAGS) $(LDFLAGS) -o $@ $< $(LDLIBS)

$(OBJDIR)/util_var.o: $(SRCROOT)/mbbsd/var.c $(BBSBASE)
	@mkdir -p $(@D)
	$(CC) $(CFLAGS) -D_BBS_UTIL_C_ -c -o $@ $<

install: $(PROGS) $(GO_BUILT)
	install -d $(BBSHOME)/bin/
	install -c -m 755 $(PROGS) $(GO_BUILT) $(BBSHOME)/bin/
	chmod 4755 $(BBSHOME)/bin/post

clean:
	rm -rf $(CLEANOBJS) $(COMPILED_PROGS)

# for bbsctl. bbsctl should be compiled with bbs and installed with root
installbbsctl: bbsctl
	rm -f $(BBSHOME)/bin/bbsctl
	cp $(SRCROOT)/util/bbsctl $(BBSHOME)/bin/bbsctl
	chown root $(BBSHOME)/bin/bbsctl
	chmod 4755 $(BBSHOME)/bin/bbsctl

-include $(DEPFILES)
