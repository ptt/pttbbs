SRCROOT:=	..
include $(SRCROOT)/pttbbs.mk

.PHONY: all clean install test

all clean install:

test:
	CGO_ENABLED=0 go test ./big5uao ./fhdr ./legacyslots ./term
