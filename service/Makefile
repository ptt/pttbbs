# The programs of the services that need the BBS; the services are in
# bof/service, but for those of ipc.svc, search.svc and utmp.svc.
SUBDIRS:=	bof friend ipc mailer mailbox gem nest person poll \
		readmark register search stash stat svc.ctl utmp

.PHONY: all clean install test $(SUBDIRS)

all clean install test: $(SUBDIRS)

$(SUBDIRS):
	$(MAKE) -C $@ $(MAKECMDGOALS)
