SRCROOT?=	../..
include $(SRCROOT)/pttbbs.mk
include $(SRCROOT)/site/gen.mk

.PHONY: all install test clean consts_gen.go

all: consts_gen.go

consts_gen.go: $(SRCROOT)/include/bof_config.h
	$(call gen_go,gen/consts.c,$@)

test: all
	CGO_ENABLED=0 go test .

install:

clean:
	rm -rf gen/.tmp.* consts_gen.go
