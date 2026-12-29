SRCROOT:=	..
include $(SRCROOT)/pttbbs.mk
vpath files/%.c $(SRCROOT)/site/adapter
vpath fs/%.c $(SRCROOT)/site/adapter

# bof: Birds Of Feather, the meta layer between BBS and community systems.
# See README.md. The core (the API, its checks, communities, persons and
# rules), the files of a BBS (files/) and the files backend (fs/).

CORE_SRCS:=	accounts.c bof.c community_fields.c mail.c modlog.c new_post.c people.c \
		policy.c readmarks.c register.c settings.c storage.c
FILES_SRCS:=	files/comment.c files/content.c crosspost.c \
		files/record.c files/timecap.c
FS_SRCS:=	fs/backend.c fs/comment.c fs/community.c fs/content.c \
		fs/crosspost.c fs/listing.c fs/mail.c fs/modlog.c fs/post.c \
		fs/report.c
# The nest.svc backend (bof_community_nest); the default backend stays
# the files one unless pttbbs.conf says otherwise.
NEST_SRCS:=	backend/nest.c
# The mailbox.svc backend of the mailboxes (CONFIG_MAILBOX).
MAILBOX_SRCS:=	backend/mailbox.c
# The person.svc backend of the accounts.
PERSON_SRCS:=	backend/person.c
SRCS:=	$(CORE_SRCS) $(FILES_SRCS) $(FS_SRCS) $(NEST_SRCS) $(MAILBOX_SRCS) \
	$(PERSON_SRCS)
LIB:=	libbof$(LIBSUFFIX).a
# For programs other than the BBS (gateways): BoF, a way to open it, and
# the globals of the BBS (SHM, ...), as util has them.
GATEWAY_LIB:=	libbof_gateway$(LIBSUFFIX).a
OBJS:=	$(addprefix $(OBJDIR)/,$(SRCS:.c=.o))

TESTS:=	tests/test_bof tests/test_post tests/test_modlog tests/test_readmarks \
		tests/test_storage tests/test_people tests/test_gateway \
		tests/test_nest tests/test_community tests/test_mail
# The tests of the UTF-8 build (make test-utf8) are apart.
ifeq ($(BUILD_UTF8),1)
TESTS:=	$(addsuffix -utf8,$(TESTS))
endif
TEST_LDFLAGS:=	-L. -L$(SRCROOT)/common/bbs -L$(SRCROOT)/common/sys \
		-L$(SRCROOT)/common/osdep
TEST_LDLIBS:=	-lbof$(LIBSUFFIX) -lcmbbs$(LIBSUFFIX) -lcmsys$(LIBSUFFIX) \
		-losdep$(LIBSUFFIX) $(LDLIBS)

.PHONY: all clean install test test-utf8 utf8

all:	$(SRCROOT)/include/var.h $(LIB) $(GATEWAY_LIB)
	$(MAKE) -C service

# The libraries with texts in UTF-8 (BUILD_UTF8, see pttbbs.mk), e.g. for
# a Lemmy gateway: libbof_gateway-utf8.a and common/*/lib*-utf8.a.
utf8:
	$(MAKE) -C $(SRCROOT)/common utf8
	$(MAKE) BUILD_UTF8=1 all

$(LIB): $(OBJS)
	rm -f $@
	$(AR) rcs $@ $^

$(GATEWAY_LIB): $(OBJS) $(OBJDIR)/gateway.o $(OBJDIR)/gateway_var.o
	rm -f $@
	$(AR) rcs $@ $^

# The globals of the BBS (SHM, ...), as util has them.
$(OBJDIR)/gateway_var.o $(OBJDIR)/tests/var.o: $(SRCROOT)/mbbsd/var.c $(SRCROOT)/include/var.h
	@mkdir -p $(@D)
	$(CC) $(CFLAGS) -D_BBS_UTIL_C_ -c -o $@ $<

# Links with the gateway library alone.
tests/test_gateway$(LIBSUFFIX): $(OBJDIR)/tests/test_gateway.o $(GATEWAY_LIB)
	$(CC) $(CFLAGS) $< -o $@ -L. -L$(SRCROOT)/common/bbs -L$(SRCROOT)/common/sys \
		-L$(SRCROOT)/common/osdep -lbof_gateway$(LIBSUFFIX) -lcmbbs$(LIBSUFFIX) \
		-lcmsys$(LIBSUFFIX) -losdep$(LIBSUFFIX) $(LDLIBS)

$(filter-out tests/test_gateway%,$(TESTS)): tests/test_%$(LIBSUFFIX): $(OBJDIR)/tests/test_%.o $(OBJDIR)/tests/var.o $(LIB)
	$(CC) $(CFLAGS) $< $(OBJDIR)/tests/var.o -o $@ $(TEST_LDFLAGS) $(TEST_LDLIBS)

test: $(TESTS)
	@for t in $(TESTS); do echo "== $$t"; ./$$t || exit 1; done

test-utf8: utf8
	$(MAKE) BUILD_UTF8=1 test

install:

clean:
	rm -rf $(CLEANOBJS) libbof.a libbof_gateway.a libbof-utf8.a \
		libbof_gateway-utf8.a $(TESTS) $(addsuffix -utf8,$(TESTS))

-include $(DEPFILES)
