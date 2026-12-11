# Usually you won't build everything for upgrading, so we let you decide what to run.

SRCROOT=	..
include $(SRCROOT)/pttbbs.mk

CFLAGS+= -DPTTBBS_UTIL

BBSBASE=	$(SRCROOT)/include/var.h

UTIL_OBJS=	../util/$(OBJDIR)/util_var.o

LDLIBS:=  $(UTIL_OBJS) \
	  $(SRCROOT)/common/bbs/libcmbbs.a \
	  $(SRCROOT)/common/sys/libcmsys.a \
	  $(SRCROOT)/common/osdep/libosdep.a \
	  $(LDLIBS)

.PHONY: all clean

all:
	@echo "Usually you won't build everything for upgrading, "
	@echo "        so we let you decide what to run."
	@echo "Please type make rDDDD_XXXX to build your upgrade program."

# A program from each <name>.c but the shared objects (listed with users).
SHARED_SRCS:=	common.c sgr66.c
UPGRADE_PROGS:=	$(basename $(filter-out $(SHARED_SRCS),$(wildcard *.c)))

$(UPGRADE_PROGS): %: $(OBJDIR)/%.o
	$(CC) $(CFLAGS) $(LDFLAGS) -o $@ $^ $(LDLIBS)

convert_sgr_66 convert_utf8: $(OBJDIR)/sgr66.o $(OBJDIR)/common.o
fix_2026h: $(OBJDIR)/common.o
migreate_board_moderators: migrate_board_moderators
# It writes the board headers through BoF.
comment_readonly: LDLIBS := $(SRCROOT)/bof/libbof.a $(LDLIBS)
# It hides the locked posts through BoF.
hide_locked_posts: LDLIBS := $(SRCROOT)/bof/libbof.a $(LDLIBS)

clean:
	rm -rf $(CLEANOBJS) $(UPGRADE_PROGS)

#$(SRCROOT)/include/var.h: $(SRCROOT)/mbbsd/var.c
#	cd $(SRCROOT)/mbbsd; $(MAKE) $(SRCROOT)/include/var.h

-include $(DEPFILES)
