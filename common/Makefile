SRCROOT=        ..
include $(SRCROOT)/pttbbs.mk

SUBDIRS:=	bbs osdep sys

.PHONY: all clean install utf8 $(SUBDIRS)

all: $(SUBDIRS)

# The libraries with texts in UTF-8 (BUILD_UTF8, see pttbbs.mk).
utf8:
	$(MAKE) BUILD_UTF8=1 all

$(SUBDIRS):
	$(MAKE) -C $@

install: all
	@true

clean:
	@for dir in $(SUBDIRS); do \
		$(MAKE) -C $$dir $@ || exit 1; \
	done
