SRCROOT?=	../../..
include $(SRCROOT)/pttbbs.mk

GO_LDFLAGS=	-ldflags "-X main.defaultBBSHome=$(BBSHOME)"

.PHONY: all test install clean mailer.svc mailer.ctl

# Standalone bof builds; service/mailer installs the site binaries.
all: mailer.svc mailer.ctl

mailer.svc:
	go build $(GO_LDFLAGS) -o mailer.svc .

mailer.ctl:
	go build $(GO_LDFLAGS) -o mailer.ctl ./cmd/mailer.ctl

test:
	go test ./...

install:

clean:
	rm -f mailer.svc mailer.ctl
