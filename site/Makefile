SRCROOT:=	..
include $(SRCROOT)/pttbbs.mk

# What connects bof to this BBS: the files backend and the records in C
# (adapter/), its constants, SHM and readers in Go.
SUBDIRS:=	adapter siteconst shm read

.PHONY: all check-ascii clean install test $(SUBDIRS)

all: $(SUBDIRS)

$(SUBDIRS):
	$(MAKE) -C $@


# The texts for people are in include/bof_strings.h.
check-ascii:
	@! LC_ALL=C grep -nP '[^\x00-\x7F]' */gen/*.c

test: check-ascii all
	CGO_ENABLED=0 go test ./big5uao ./fhdr ./legacyslots ./term
	$(MAKE) -C siteconst test
	$(MAKE) -C read test

install:

clean:
	@for dir in $(SUBDIRS); do $(MAKE) -C $$dir $@ || exit 1; done
