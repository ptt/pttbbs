SRCROOT?=	.
OSTYPE:=	$(shell uname)

# Detect best compiler
#
CC:=		gcc
CXX:=		g++

CLANG:=		$(strip $(shell command -v clang >/dev/null 2>&1 && echo 1 || echo 0))
CCACHE:=	$(strip $(shell command -v ccache >/dev/null 2>&1 && echo 1 || echo 0))

ifdef WITHOUT_CLANG
CLANG:=		0
else ifeq ($(CLANG),1)
CC:=		clang
CXX:=		clang++
endif

ifeq ($(CCACHE),1)
CC:=		ccache $(CC)
CXX:=		ccache $(CXX)
endif

BBSCONF:=	$(SRCROOT)/pttbbs.conf
# The macros pttbbs.conf defines as nothing or 1, for DEF_CHECK, and its
# BBSHOME: read with one `$(CC) -E` per build (the top makefile includes
# this too) instead of one per check in every makefile, and handed to the
# sub-makes in the environment. Plain sed -E, as on BSD.
ifneq ($(PTT_CONF_FILE),$(abspath $(BBSCONF)))
PTT_CONF_DUMP:=	$(shell $(CC) -x c -E -dM -I$(SRCROOT)/include $(BBSCONF) 2>/dev/null | \
		sed -n -E -e 's/^#define[[:blank:]]+BBSHOME[[:blank:]]+"([^"]*)".*/BBSHOME=\1/p' \
		-e 's/^#define[[:blank:]]+([A-Za-z0-9_]+)([[:blank:]]+1)?[[:blank:]]*$$/\1/p')
export PTT_CONF_ON:=	$(filter-out BBSHOME=%,$(PTT_CONF_DUMP))
export CONF_BBSHOME:=	$(patsubst BBSHOME=%,%,$(filter BBSHOME=%,$(PTT_CONF_DUMP)))
export PTT_CONF_FILE:=	$(abspath $(BBSCONF))
endif
# Helper to check if a feature flag is #defined in pttbbs.conf for GNU Make
DEF_CHECK=	$(if $(filter $1,$(PTT_CONF_ON)),YES)

BBSHOME?=	$(if $(CONF_BBSHOME),$(CONF_BBSHOME),$(HOME))

# Go caches cgo builds without watching include/ or the C libraries; a
# hash of them in CGO_CFLAGS (-DPTT_CGO_DEPS) builds them again on change.
CGO_DEPS_HASH=	$(shell cat $(SRCROOT)/pttbbs.conf $(SRCROOT)/include/*.h \
		$(SRCROOT)/common/*/lib*.a 2>/dev/null | cksum | cut -d' ' -f1)

# BUILD_UTF8=1 builds the libraries (common/, bof/) with texts in UTF-8
# (MB_IS_UTF8) next to the site's own, for programs that speak UTF-8 such
# as a Lemmy gateway: objects in .obj-utf8/, libraries named *-utf8.a.
# The files of the site stay as they are (STORAGE_IS_*).
ifeq ($(BUILD_UTF8),1)
MB_IS_UTF8:=	1
LIBSUFFIX:=	-utf8
endif

ifeq ($(MB_IS_UTF8),)
MB_IS_UTF8:=	$(if $(call DEF_CHECK,MB_IS_UTF8),1,)
endif
ifeq ($(MB_IS_UTF8),1)
EXT_CFLAGS+=	-DMB_IS_UTF8=1
EXT_CXXFLAGS+=	-DMB_IS_UTF8=1
EXEC_CHARSET:=	utf-8
else
EXEC_CHARSET:=	big5
endif

ifeq ($(CLANG),1)
CC:=		$(abspath $(SRCROOT)/mk/clang_src.py) $(CC)
CXX:=		$(abspath $(SRCROOT)/mk/clang_src.py) $(CXX)
endif
EXT_CFLAGS+=	-finput-charset=big5 -fexec-charset=$(EXEC_CHARSET)
EXT_CXXFLAGS+=	-finput-charset=big5 -fexec-charset=$(EXEC_CHARSET)

# $(call say,COLOR,TEXT) for a recipe: TEXT in bold COLOR (tput setaf: 1
# red, 2 green, 3 yellow) on a terminal; plain otherwise, or with NO_COLOR.
say=	if [ -t 1 ] && [ -z "$$NO_COLOR" ] && tput setaf 1 >/dev/null 2>&1; then \
		printf '%s%s%s\n' "$$(tput bold; tput setaf $(1))" "$(2)" "$$(tput sgr0)"; \
	else printf '%s\n' "$(2)"; fi

# Common build flags

# Objects go to .obj/ of each directory (OBJDIR, by the rules at the end).
# Each compile also writes the headers it read into <output>.d, which the
# makefiles include (DEPFILES): a changed header rebuilds what uses it.
OBJDIR:=	.obj$(LIBSUFFIX)
PTT_DEPFLAGS:=	-MMD -MP
DEPFILES=	$(wildcard $(OBJDIR)/*.d $(OBJDIR)/*/*.d)
# For clean: also what older builds left next to the sources.
CLEANOBJS=	.obj .obj-utf8 $(wildcard *.o */*.o *.d */*.d)

PTT_WARN:=	-Wall -Wextra -Wformat=2 -Werror=vla -Werror=alloca \
		-Wno-missing-field-initializers -Wno-address-of-packed-member
PTT_CFLAGS:=	$(PTT_WARN) -pipe -fstack-protector-strong $(PTT_DEPFLAGS) \
		-DBBSHOME='"$(BBSHOME)"' -I$(SRCROOT)/include -I$(SRCROOT)/bof/include -I$(SRCROOT)/site/include
PTT_CXXFLAGS:=	$(PTT_WARN) -pipe -fstack-protector-strong $(PTT_DEPFLAGS) \
		-DBBSHOME='"$(BBSHOME)"' -I$(SRCROOT)/include -I$(SRCROOT)/bof/include -I$(SRCROOT)/site/include
PTT_LDFLAGS:=	-Wl,--as-needed

# Optimization level (e.g. make OPTFLAGS=-Os for smaller programs).
OPTFLAGS?=	-O3

ifeq ($(CLANG),1)
PTT_CFLAGS+=	-Qunused-arguments -Wno-parentheses-equality \
		-fcolor-diagnostics -Wno-invalid-source-encoding \
		-Wthread-safety -Werror
PTT_CXXFLAGS+=	-Wno-invalid-source-encoding -Wthread-safety
else
PTT_CFLAGS+=	-Wno-format-truncation \
                -Wno-incompatible-pointer-types \
                -Wno-implicit-fallthrough
endif

# enable assert()
#PTT_CFLAGS+=	-DNDEBUG 

# Platform specific build flags

ifeq ($(OSTYPE),Darwin)
PTT_CFLAGS+=	-I/opt/local/include -DNEED_SETPROCTITLE
PTT_CXXFLAGS+=	-I/opt/local/include
PTT_LDFLAGS+=	-L/opt/local/lib
PTT_LDLIBS+=	-liconv
endif

# Full RELRO: resolve all symbols at startup and make the GOT read-only, so
# children forked from mbbsd share it instead of copying it on lazy binding.
ifneq ($(filter Linux FreeBSD,$(OSTYPE)),)
PTT_LDFLAGS+=	-Wl,-z,relro,-z,now
endif

ifeq (${OSTYPE},Linux)
PTT_LDLIBS+=    -lrt -pthread
endif

ifeq (${OSTYPE},FreeBSD)
# FreeBSD特有的環境
PTT_CFLAGS+=	-I/usr/local/include
PTT_CXXFLAGS+=	-I/usr/local/include
PTT_LDFLAGS+=	-L/usr/local/lib
PTT_LDLIBS+=	-lkvm -liconv -lexecinfo
endif

# 若有定義 PROFILING
ifdef PROFILING
PTT_CFLAGS+=	-pg
PTT_CXXFLAGS+=	-pg
PTT_LDFLAGS+=	-pg
NO_OMITFP=	yes
NO_FORK=	yes
endif

# 若有定義 DEBUG, 則在 CFLAGS內定義 DEBUG
ifdef DEBUG
GDB=		1
PTT_CFLAGS+=	-DDEBUG 
PTT_CXXFLAGS+=	-DDEBUG 
endif

ifdef GDB
CFLAGS:=	-g -O0 $(PTT_CFLAGS) $(EXT_CFLAGS)
CXXFLAGS:=	-g -O0 $(PTT_CXXFLAGS) $(EXT_CXXFLAGS)
LDFLAGS:=	-O0 $(PTT_LDFLAGS)
LDLIBS:=	$(PTT_LDLIBS)
else
CFLAGS:=	-g $(OPTFLAGS) $(PTT_CFLAGS) $(EXT_CFLAGS)
CXXFLAGS:=	-g $(OPTFLAGS) $(PTT_CXXFLAGS) $(EXT_CXXFLAGS)
LDFLAGS:=	$(OPTFLAGS) $(PTT_LDFLAGS)
LDLIBS:=	$(PTT_LDLIBS)

ifdef OMITFP
CFLAGS+=	-fomit-frame-pointer
CXXFLAGS+=	-fomit-frame-pointer
endif
endif

LDADD=		$(LDLIBS)

# 若有定義 NO_FORK, 則在 CFLAGS內定義 NO_FORK
ifdef NO_FORK
CFLAGS+=	-DNO_FORK
CXXFLAGS+=	-DNO_FORK
endif

######################################
# Settings for common libraries

#######################################################################
# conditional configurations and optional modules
#######################################################################


# Expanded where used (only by some daemons), not by every makefile that
# includes this one: pkg-config takes about a second for grpc++.

#libevent
LIBEVENT_CFLAGS=	$(shell (pkg-config --cflags libevent_pthreads || true) 2>/dev/null)
LIBEVENT_LIBS_L=	$(shell (pkg-config --libs-only-L libevent_pthreads || true) 2>/dev/null)
LIBEVENT_LIBS_l=	$(shell (pkg-config --libs-only-l libevent_pthreads || true) 2>/dev/null)

# grpc++
GRPCPP_CFLAGS=		$(shell (pkg-config --cflags grpc++ || true) 2>/dev/null)
GRPCPP_LIBS_L=		$(shell (pkg-config --libs-only-L grpc++ || true) 2>/dev/null)
GRPCPP_LIBS_l=		$(shell (pkg-config --libs-only-l grpc++ || true) 2>/dev/null)

# protobuf
PROTOBUF_CFLAGS=	$(shell (pkg-config --cflags protobuf || true) 2>/dev/null)
PROTOBUF_LIBS_L=	$(shell (pkg-config --libs-only-L protobuf || true) 2>/dev/null)
PROTOBUF_LIBS_l=	$(shell (pkg-config --libs-only-l protobuf || true) 2>/dev/null)

# gflags
GFLAGS_CFLAGS=		$(shell (pkg-config --cflags gflags || true) 2>/dev/null)
GFLAGS_LIBS_L=		$(shell (pkg-config --libs-only-L gflags || true) 2>/dev/null)
GFLAGS_LIBS_l=		$(shell (pkg-config --libs-only-l gflags || true) 2>/dev/null)

# fromd: IP databases. The old GeoIP database needs no reloading.
ENABLE_MAXMIND_DB?=	n
ENABLE_GEOIP_DB?=	y

######################################

.DEFAULT_GOAL := all

.clang_complete:
	make CC='~/.vim/bin/cc_args.py clang' clean all

$(SRCROOT)/include/var.h:	$(SRCROOT)/mbbsd/var.c
	python3 $(SRCROOT)/mk/parsevar.py < $(SRCROOT)/mbbsd/var.c > $(SRCROOT)/include/var.h


.PHONY: all .clang_complete ctags

# var.h first: generated, and most sources include it.
$(OBJDIR)/%.o: %.c | $(SRCROOT)/include/var.h
	@mkdir -p $(@D)
	$(CC) $(CFLAGS) -c $< -o $@

$(OBJDIR)/%.o: %.cc | $(SRCROOT)/include/var.h
	@mkdir -p $(@D)
	$(CXX) $(CXXFLAGS) -c $< -o $@

$(OBJDIR)/%.o: %.cpp | $(SRCROOT)/include/var.h
	@mkdir -p $(@D)
	$(CXX) $(CXXFLAGS) -c $< -o $@
