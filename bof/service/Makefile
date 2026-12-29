# The services that need nothing of the BBS; the programs of the others are in
# service.
SUBDIRS:=	friend gem mailbox mailer nest notify person poll readmark register stash stat

.PHONY: all clean install test $(SUBDIRS)

all clean install: $(SUBDIRS)

test: $(SUBDIRS)
	CGO_ENABLED=0 go test -v .

$(SUBDIRS):
	$(MAKE) -C $@ $(MAKECMDGOALS)
