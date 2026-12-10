SUBDIRS:=	friend ipc mailer mailbox gem nest person poll readmark register rotatelog search stat utmp

.PHONY: all clean install test $(SUBDIRS)

all clean install test: $(SUBDIRS)

$(SUBDIRS):
	$(MAKE) -C $@ $(MAKECMDGOALS)
