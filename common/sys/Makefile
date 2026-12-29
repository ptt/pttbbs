SRCROOT=	../..
include $(SRCROOT)/pttbbs.mk

SRCS:=	daemon.c file.c lock.c net.c sort.c string.c time.c \
	crypt.c bcrypt.c record.c vector.c telnet.c vbuf.c vtkbd.c \
	wcwidth.c big5.c buffer.c thttp.c 2fa.c
# These are of bof, but everything uses them.
SRCS+=	datetime.c fileio.c logfile.c records.c secrets.c shm.c sockio.c text.c utf8.c
vpath %.c $(SRCROOT)/bof/util

LIB:=	libcmsys.a
OBJS:=	$(addprefix $(OBJDIR)/,$(SRCS:.c=.o))

.PHONY: all clean install

all: $(LIB)

$(LIB): $(OBJS)
	rm -f $@
	$(AR) rcs $@ $^

big5.c: big5data.tar.bz2 big5_gen.py
	./big5_gen.py > big5.c

install:

clean:
	rm -rf $(CLEANOBJS) libcmsys.a

-include $(DEPFILES)
