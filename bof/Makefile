SRCROOT:=	..
include $(SRCROOT)/pttbbs.mk

# BoF speaks UTF-8 regardless of the BBS's memory encoding (MB_IS_*).
CFLAGS+=	-fexec-charset=utf-8

# bof: Birds Of Feather, the meta layer between BBS and community systems.
# See README.md. The core (the API, its checks, communities, persons and
# rules) and the backends of the services. The files backend is of the BBS
# (site/adapter).

CORE_SRCS:=	accounts.c bof.c community_fields.c crosspost.c \
		site_default.c mail.c modlog.c new_post.c people.c policy.c \
		post_text.c readmarks.c register.c settings.c storage.c
# The nest.svc backend (bof_community_nest).
NEST_SRCS:=	backend/nest.c
# The mailbox.svc backend of the mailboxes (CONFIG_MAILBOX).
MAILBOX_SRCS:=	backend/mailbox.c
# The person.svc backend of the accounts.
PERSON_SRCS:=	backend/person.c
SRCS:=	$(CORE_SRCS) $(NEST_SRCS) $(MAILBOX_SRCS) \
	$(PERSON_SRCS)
LIB:=	libbof.a
# For programs other than the BBS (gateways): BoF, a way to open it, and
# the globals of the BBS (SHM, ...), as util has them.
GATEWAY_LIB:=	libbof_gateway.a
OBJS:=	$(addprefix $(OBJDIR)/,$(SRCS:.c=.o))
FILES_LIB:=	$(SRCROOT)/site/adapter/libbof_files.a

TESTS:=	tests/test_bof tests/test_post tests/test_modlog tests/test_readmarks \
		tests/test_storage tests/test_people tests/test_gateway \
		tests/test_nest tests/test_community tests/test_mail \
		tests/test_util tests/test_site \
		tests/test_compat
TEST_LDFLAGS:=	-L. -L$(SRCROOT)/common/bbs -L$(SRCROOT)/common/sys \
		-L$(SRCROOT)/common/osdep
TEST_LDLIBS:=	$(BOF_LIBS) -lcmbbs -lcmsys -losdep $(LDLIBS)

.PHONY: all check-ascii check-boundary check-go check-commands check-headers check-names \
	clean install lib service test test-lib

all:	lib service

service: lib
	$(MAKE) -C service

lib:	$(SRCROOT)/include/var.h $(SRCROOT)/include/bof_config.h $(LIB) $(GATEWAY_LIB)

$(LIB): $(OBJS)
	rm -f $@
	$(AR) rcs $@ $^

# Made again as the headers of bof change, also by make -C bof alone.
.PHONY: files-lib
files-lib:
	$(MAKE) -C $(SRCROOT)/site/adapter
$(FILES_LIB): files-lib ;

# With the files backend in it, so that gateways link one library.
$(GATEWAY_LIB): $(OBJS) $(OBJDIR)/gateway.o $(OBJDIR)/gateway_var.o $(FILES_LIB)
	rm -f $@
	{ echo create $@; echo addlib $(FILES_LIB); \
		for o in $(filter %.o,$^); do echo addmod $$o; done; \
		echo save; echo end; } | $(AR) -M

# The globals of the BBS (SHM, ...), as util has them.
$(OBJDIR)/gateway_var.o $(OBJDIR)/tests/var.o: $(SRCROOT)/mbbsd/var.c $(SRCROOT)/include/var.h
	@mkdir -p $(@D)
	$(CC) $(CFLAGS) -D_BBS_UTIL_C_ -c -o $@ $<

# Links with the gateway library alone.
tests/test_gateway: $(OBJDIR)/tests/test_gateway.o $(GATEWAY_LIB)
	$(CC) $(CFLAGS) $< -o $@ -L. -L$(SRCROOT)/common/bbs -L$(SRCROOT)/common/sys \
		-L$(SRCROOT)/common/osdep -lbof_gateway -lcmbbs -lcmsys -losdep $(LDLIBS)

$(filter-out tests/test_gateway,$(TESTS)): tests/test_%: $(OBJDIR)/tests/test_%.o $(OBJDIR)/tests/var.o $(LIB) $(FILES_LIB)
	$(CC) $(CFLAGS) $< $(OBJDIR)/tests/var.o -o $@ $(TEST_LDFLAGS) $(TEST_LDLIBS)

# The texts for people are those of who links it (include/bof_strings.h).
check-ascii:
	@! LC_ALL=C grep -nP '[^\x00-\x7F]' *.[ch] include/*.h */*.c \
		$$(ls -d */*.h 2>/dev/null) | grep -av '^service/'

# No headers of the BBS (include/bof_site.h has what is called of it) but the
# settings of the site; as the compiler saw them, but for gateway_var.o, which
# is of it.
HOST_HEADERS:=	bof_config.h
check-headers: $(OBJS) $(OBJDIR)/gateway.o
	@! grep -ohE '$(subst .,\.,$(SRCROOT))/(site/)?include/[^ :]*' $(OBJS:.o=.d) $(OBJDIR)/gateway.d | \
		sort -u | grep -vxF $(HOST_HEADERS:%=-e '$(SRCROOT)/include/%')

# The names of the files and special boards of the BBS are only its own.
check-names:
	@! grep -nE '\b(FN|DIR|BN)_[A-Z0-9_]+' *.[ch] include/*.h client/*.[ch] \
		backend/*.c util/*.[ch]

check-commands:
	@python3 check_commands.py $(SRCROOT)

# What bof still knows of the BBS (boundary.txt) may only get less.
check-boundary:
	@python3 check_boundary.py

# bof builds without the site and without C, but for the logic of bof.svc.
check-go:
	@CGO_ENABLED=0 go vet -composites=false ./...

test: test-lib
	$(MAKE) -C service test

test-lib: check-ascii check-boundary check-go check-commands check-headers check-names $(TESTS)
	@for t in $(TESTS); do echo "== $$t"; ./$$t || exit 1; done
	CGO_ENABLED=0 go test ./lib/... ./siteapi/...

install: lib
	$(MAKE) -C service install

clean:
	$(MAKE) -C service clean
	rm -rf $(CLEANOBJS) libbof.a libbof_gateway.a $(TESTS)

-include $(DEPFILES)
