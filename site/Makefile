SRCROOT:=	..
include $(SRCROOT)/pttbbs.mk

SUBDIRS:=	service

.PHONY: all clean install $(SUBDIRS)

all clean install: $(SUBDIRS)

$(SUBDIRS):
	$(MAKE) -C $@ $(MAKECMDGOALS)
