SUBDIRS:=	friend ipc mailer mailbox gem nest notify person poll readmark register rotatelog search stat stash utmp

.PHONY: all clean install test $(SUBDIRS)

all clean install test: $(SUBDIRS)

$(SUBDIRS):
	$(MAKE) -C $@ $(MAKECMDGOALS)
