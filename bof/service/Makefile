# The services that need nothing of the BBS; the programs of the others are in
# service.
SUBDIRS:=	notify poll stash

.PHONY: all clean install test $(SUBDIRS)

all clean install test: $(SUBDIRS)

$(SUBDIRS):
	$(MAKE) -C $@ $(MAKECMDGOALS)
