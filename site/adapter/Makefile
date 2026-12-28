SRCROOT:=	../..
include $(SRCROOT)/pttbbs.mk

# The files backend of bof: the files of a BBS as primitives (files/), and the
# calls of the API done with them (fs/). It is the backend of a site without
# nest.svc, and the cache of nest.svc on others. libbof needs it (bof_site)
# and it needs libbof: link both by $(BOF_LIBS).
SRCS:=	accounts.c ask.c convert.c host.c money.c notify.c files/content.c \
	files/record.c files/timecap.c fs/backend.c \
	fs/comment.c fs/community.c fs/content.c fs/crosspost.c fs/listing.c \
	fs/mail.c fs/modlog.c fs/post.c fs/report.c
LIB:=	libbof_files.a
OBJS:=	$(addprefix $(OBJDIR)/,$(SRCS:.c=.o))
TEST_LDFLAGS:=	-L$(SRCROOT)/bof -L$(SRCROOT)/common/bbs -L$(SRCROOT)/common/sys \
		-L$(SRCROOT)/common/osdep
TEST_LDLIBS:=	$(BOF_LIBS) -lcmbbs -lcmsys -losdep $(LDLIBS)

.PHONY: all clean install test

all:	$(SRCROOT)/include/var.h $(LIB)

$(LIB): $(OBJS)
	rm -f $@
	$(AR) rcs $@ $^

$(OBJDIR)/test_convert.o: test_convert.c
	@mkdir -p $(@D)
	$(CC) $(CFLAGS) -I$(SRCROOT)/bof/tests -c -o $@ $<

$(OBJDIR)/var.o: $(SRCROOT)/mbbsd/var.c $(SRCROOT)/include/var.h
	@mkdir -p $(@D)
	$(CC) $(CFLAGS) -D_BBS_UTIL_C_ -c -o $@ $<

test_convert: $(OBJDIR)/test_convert.o $(OBJDIR)/var.o $(LIB) $(SRCROOT)/bof/libbof.a
	$(CC) $(CFLAGS) $(OBJDIR)/test_convert.o $(OBJDIR)/var.o -o $@ $(TEST_LDFLAGS) $(TEST_LDLIBS)

test: all test_convert
	./test_convert

install:

clean:
	rm -rf $(CLEANOBJS) libbof_files.a test_convert

-include $(DEPFILES)
