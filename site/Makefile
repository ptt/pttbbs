SRCROOT:=	..
include $(SRCROOT)/pttbbs.mk

# What connects bof to this BBS: the files backend and the records in C
# (adapter/), its constants, SHM and readers in Go, and the programs of the
# services.
SUBDIRS:=	adapter siteconst shm read service

.PHONY: all check-ascii check-rules clean install test $(SUBDIRS)

all: $(SUBDIRS)

$(SUBDIRS):
	$(MAKE) -C $@

service: adapter siteconst shm

# The texts for people are in include/bof_strings.h.
check-ascii:
	@! LC_ALL=C grep -nP '[^\x00-\x7F]' */gen/*.c

# Who may do what is in policy/; mbbsd/permissions.txt may only get less.
check-rules:
	@python3 policy/check_rules.py ../mbbsd/permissions.txt ../mbbsd/*.c

test: check-ascii check-rules all
	$(MAKE) -C adapter test
	CGO_ENABLED=0 go test ./big5uao ./fhdr ./term
	$(MAKE) -C siteconst test
	$(MAKE) -C read test
	$(MAKE) -C service test

install:
	$(MAKE) -C service install

clean:
	@for dir in $(SUBDIRS); do $(MAKE) -C $$dir $@ || exit 1; done
