# Usually you won't build everything for upgrading, so we let you decide what to run.

SRCROOT=	..
include $(SRCROOT)/pttbbs.mk

CFLAGS+= -DPTTBBS_UTIL

BBSBASE=	$(SRCROOT)/include/var.h

UTIL_OBJS=	../util/util_var.o

LDLIBS:=  $(UTIL_OBJS) \
	  $(SRCROOT)/common/bbs/libcmbbs.a \
	  $(SRCROOT)/common/sys/libcmsys.a \
	  $(SRCROOT)/common/osdep/libosdep.a \
	  $(LDLIBS)

.PHONY: all

all:
	@echo "Usually you won't build everything for upgrading, "
	@echo "        so we let you decide what to run."
	@echo "Please type make rDDDD_XXXX to build your upgrade program."

convert_sgr_66: convert_sgr_66.c sgr66.o common.o
convert_utf8: convert_utf8.c sgr66.o common.o
fix_2026h: fix_2026h.c common.o
board_split_title: board_split_title.c
board_posttype_to_file: board_posttype_to_file.c
dir_recommend_to_rating: dir_recommend_to_rating.c
migrate_board_moderators: migrate_board_moderators.c
migreate_board_moderators: migrate_board_moderators
comment_readonly: comment_readonly.c
# It writes the board headers through BoF.
comment_readonly: LDLIBS := $(SRCROOT)/bof/libbof.a $(LDLIBS)
clean_log_posts: clean_log_posts.c
digest_to_gem: digest_to_gem.c
# It purges and puts back posts through BoF.
fix_g_posts: fix_g_posts.c
fix_g_posts: LDLIBS := $(SRCROOT)/bof/libbof.a $(LDLIBS)
# It hides the locked posts through BoF.
hide_locked_posts: hide_locked_posts.c
hide_locked_posts: LDLIBS := $(SRCROOT)/bof/libbof.a $(LDLIBS)
stamp_user_lists: stamp_user_lists.c

#$(SRCROOT)/include/var.h: $(SRCROOT)/mbbsd/var.c
#	cd $(SRCROOT)/mbbsd; $(MAKE) $(SRCROOT)/include/var.h
