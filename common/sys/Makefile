SRCROOT=	../..
include $(SRCROOT)/pttbbs.mk
vpath %.c $(SRCROOT)/bof/util

SRCS:=	daemon.c file.c lock.c logfile.c net.c sort.c string.c time.c \
	crypt.c bcrypt.c record.c vector.c telnet.c vbuf.c vtkbd.c \
	utf8.c wcwidth.c big5.c buffer.c thttp.c 2fa.c

LIB:=	libcmsys$(LIBSUFFIX).a
OBJS:=	$(addprefix $(OBJDIR)/,$(SRCS:.c=.o))

.PHONY: all clean install

all: $(LIB)

$(LIB): $(OBJS)
	$(AR) rcs $@ $^

big5.c: big5data.tar.bz2 big5_gen.py
	./big5_gen.py > big5.c

install:

clean:
	rm -rf $(CLEANOBJS) libcmsys.a libcmsys-utf8.a

-include $(DEPFILES)
