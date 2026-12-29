# The services that need nothing of the BBS; the programs of the others are in
# service.
SUBDIRS:=	friend notify poll register stash stat

.PHONY: all clean install test $(SUBDIRS)

all clean install test: $(SUBDIRS)

$(SUBDIRS):
	$(MAKE) -C $@ $(MAKECMDGOALS)
