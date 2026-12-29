SRCROOT?=	../../..
include $(SRCROOT)/pttbbs.mk

GO_LDFLAGS=	-ldflags "-X main.defaultBBSHome=$(BBSHOME)"

.PHONY: all test install clean register.svc register.ctl

# register.svc here is the standalone bof build; service/register installs the site one.
all: register.svc register.ctl

register.svc:
	go build $(GO_LDFLAGS) -o register.svc .

register.ctl:
	go build $(GO_LDFLAGS) -o register.ctl ./cmd/register.ctl

test:
	go test ./...

install: register.ctl
	install -d $(BBSHOME)/bin/
	install -c -m 755 register.ctl $(BBSHOME)/bin/

clean:
	rm -f register.svc register.ctl
