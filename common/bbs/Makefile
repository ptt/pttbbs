SRCROOT:=	../..
include $(SRCROOT)/pttbbs.mk

SRCS:=	accounts.c log.c money.c names.c path.c time.c string.c fhdr_stamp.c cache.c \
	passwd.c filehdr.c boardhdr.c boardlinks.c banip.c inscreen.c search.c shm.c cgo.c message.c \
	friend.c 2fa.c aids.c svc.c stat.c ipc.c activity.c content.c \
	mail.c mailbox.c notice.c geoip.c userinfo.c gem.c gem_digest.c gem_path.c lottery.c pollsvc.c stashsvc.c bofsvc.c bof_strings.c bof_compat.c svcmsg.c svcjson.c \
	scratch.c userlist.c person.c person_shm.c utmp_shm.c legacy_slots.c register_svc.c

# The clients of the services are of bof, but the rest of the library calls
# them.
vpath %.c $(SRCROOT)/bof/client
LIB:=	libcmbbs.a
OBJS:=	$(addprefix $(OBJDIR)/,$(SRCS:.c=.o))

# BoF texts (bof_strings.h) and notices (notice.h) are always UTF-8.
$(OBJDIR)/bof_strings.o $(OBJDIR)/notice.o $(OBJDIR)/test_notice.o: CFLAGS += -fexec-charset=utf-8

.PHONY: all clean install test

TESTS:=	test_person_shm test_utmp_shm test_svcmsg test_notice

test:	$(TESTS)
	@for t in $(TESTS); do ./$$t || exit 1; done

test_person_shm: $(OBJDIR)/test_person_shm.o $(LIB)
	$(CC) $(CFLAGS) -o $@ $^ ../sys/libcmsys.a ../osdep/libosdep.a -lrt -pthread

test_utmp_shm: $(OBJDIR)/test_utmp_shm.o $(LIB)
	$(CC) $(CFLAGS) -o $@ $^ ../sys/libcmsys.a ../osdep/libosdep.a -lrt -pthread

test_svcmsg: $(OBJDIR)/test_svcmsg.o $(LIB)
	$(CC) $(CFLAGS) -o $@ $^ ../sys/libcmsys.a ../osdep/libosdep.a -lrt -pthread

test_notice: $(OBJDIR)/test_notice.o $(LIB)
	$(CC) $(CFLAGS) -o $@ $^ ../sys/libcmsys.a ../osdep/libosdep.a -lrt -pthread

all:	$(SRCROOT)/include/var.h $(LIB)

$(LIB): $(OBJS)
	rm -f $@
	$(AR) rcs $@ $^

install:

clean:
	rm -rf $(CLEANOBJS) libcmbbs.a $(TESTS)

-include $(DEPFILES)
