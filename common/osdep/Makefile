SRCROOT=	../..
include $(SRCROOT)/pttbbs.mk

SRCS:=	cpuload.c proctitle.c strlcat.c strlcpy.c memusage.c
LIB:=	libosdep.a
OBJS:=	$(addprefix $(OBJDIR)/,$(SRCS:.c=.o))

.PHONY: all clean install

all: $(LIB)

$(LIB): $(OBJS)
	$(AR) rcs $@ $^

install:

clean:
	rm -rf $(CLEANOBJS) libosdep.a

-include $(DEPFILES)
