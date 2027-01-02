SRCROOT ?= ..
include $(SRCROOT)/pttbbs.mk

# Base daemons always built
SUBDIRS := logind

# Conditional daemons based on pttbbs.conf
ifneq ($(call DEF_CHECK,CONFIG_ANGEL),)
SUBDIRS += angelbeats
endif

ifneq ($(call DEF_CHECK,FROMD),)
SUBDIRS += fromd
endif

ifneq ($(call DEF_CHECK,QUERY_ARTICLE_URL),)
SUBDIRS += mand boardd
endif

# The others run from where they are built, and have no install.
INSTALL_SUBDIRS := $(filter logind angelbeats,$(SUBDIRS))

.PHONY: all clean install $(SUBDIRS)

all: $(SUBDIRS)

$(SUBDIRS):
	$(MAKE) -C $@

clean:
	@for dir in $(SUBDIRS); do \
		$(MAKE) -C $$dir $@ || exit 1; \
	done

install:
	@for dir in $(INSTALL_SUBDIRS); do \
		$(MAKE) -C $$dir $@ || exit 1; \
	done
