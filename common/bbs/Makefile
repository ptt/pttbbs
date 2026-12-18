SRCROOT:=	../..
include $(SRCROOT)/pttbbs.mk

SRCS:=	log.c money.c names.c path.c time.c string.c fhdr_stamp.c cache.c \
	passwd.c filehdr.c boardhdr.c boardlinks.c banip.c search.c shm.c cgo.c message.c \
	friend.c 2fa.c aids.c svc.c stat.c ipc.c activity.c content.c \
	mail.c mailbox.c userinfo.c gem.c gem_digest.c lottery.c pollsvc.c \
	scratch.c userlist.c register_svc.c
LIB:=	libcmbbs.a
OBJS:=	$(addprefix $(OBJDIR)/,$(SRCS:.c=.o))

.PHONY: all clean install

all:	$(SRCROOT)/include/var.h $(LIB)

$(LIB): $(OBJS)
	rm -f $@
	$(AR) rcs $@ $^

install:

clean:
	rm -rf $(CLEANOBJS) $(LIB)

-include $(DEPFILES)
