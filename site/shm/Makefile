SRCROOT?=	../..
include $(SRCROOT)/pttbbs.mk
include $(SRCROOT)/site/gen.mk

.PHONY: all install test clean layout_gen.go

all: layout_gen.go

layout_gen.go: $(SRCROOT)/include/bof_config.h
	$(call gen_go,gen/layout.c,$@)

test: all
	CGO_ENABLED=0 go test .

install:

clean:
	rm -rf gen/.tmp.* layout_gen.go
