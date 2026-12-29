# For the config, read once here for every sub-make.
SRCROOT:=	.
include pttbbs.mk

# bof/server after bof, whose libraries it links in their UTF-8 variant.
SUBDIRS:=	common bof site service util util/rotatelog mbbsd

# Local services
SUBDIRS+=$(wildcard service-private)

.PHONY: all build clean install $(SUBDIRS)

# What failed is told again at the end, after the output of the other
# directories (make -j goes on with them).
FAILED:=	$(CURDIR)/.build-failed

all:
	@rm -f $(FAILED)
	@$(MAKE) --no-print-directory build || { \
		echo; $(call say,1,==== BUILD FAILED: $$(cat $(FAILED) 2>/dev/null | xargs) ====); \
		rm -f $(FAILED); exit 1; }
	@$(call say,2,==== BUILD OK ====)

build: $(SUBDIRS)

bof: common
mbbsd: common bof
util: common bof
site: common bof
service: common bof site
util/rotatelog: common
service-private: common

$(SUBDIRS):
	@$(MAKE) -C $@ || { echo $@ >> $(FAILED); exit 1; }

clean install:
	@for dir in $(SUBDIRS); do \
		$(MAKE) -C $$dir $@ || exit 1; \
	done
