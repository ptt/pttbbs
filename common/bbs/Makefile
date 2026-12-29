SRCROOT:=	../..
include $(SRCROOT)/pttbbs.mk
vpath %.c $(SRCROOT)/bof/client

SRCS:=	log.c money.c names.c path.c time.c string.c fhdr_stamp.c cache.c \
	passwd.c filehdr.c boardhdr.c boardlinks.c banip.c search.c shm.c cgo.c message.c \
	friend.c 2fa.c aids.c svc.c stat.c ipc.c activity.c content.c \
	mail.c mailbox.c userinfo.c gem.c gem_digest.c lottery.c pollsvc.c stashsvc.c bofsvc.c svcmsg.c \
	scratch.c userlist.c person.c person_shm.c utmp_shm.c legacy_slots.c register_svc.c
LIB:=	libcmbbs$(LIBSUFFIX).a
OBJS:=	$(addprefix $(OBJDIR)/,$(SRCS:.c=.o))

.PHONY: all clean install test

TESTS:=	test_person_shm test_utmp_shm test_svcmsg

test:	$(TESTS)
	@for t in $(TESTS); do ./$$t || exit 1; done

test_person_shm: $(OBJDIR)/test_person_shm.o $(LIB)
	$(CC) $(CFLAGS) -o $@ $^ ../sys/libcmsys$(LIBSUFFIX).a ../osdep/libosdep$(LIBSUFFIX).a -lrt -pthread

test_utmp_shm: $(OBJDIR)/test_utmp_shm.o $(LIB)
	$(CC) $(CFLAGS) -o $@ $^ ../sys/libcmsys$(LIBSUFFIX).a ../osdep/libosdep$(LIBSUFFIX).a -lrt -pthread

test_svcmsg: $(OBJDIR)/test_svcmsg.o $(LIB)
	$(CC) $(CFLAGS) -o $@ $^ ../sys/libcmsys$(LIBSUFFIX).a ../osdep/libosdep$(LIBSUFFIX).a -lrt -pthread

all:	$(SRCROOT)/include/var.h $(LIB)

$(LIB): $(OBJS)
	rm -f $@
	$(AR) rcs $@ $^

install:

clean:
	rm -rf $(CLEANOBJS) libcmbbs.a libcmbbs-utf8.a $(TESTS)

-include $(DEPFILES)
