# For the makefiles of Go packages with constants from the C headers. They
# depend on pttbbs.conf, so they are made at each build and not kept in git.

# $(call gen_go,PROGRAM.c,OUT.go): OUT.go is what PROGRAM prints, touched only
# if that changed. Services that need it may make it at the same time.
gen_go=	t=$$(mktemp -d gen/.tmp.XXXXXX) && trap 'rm -rf "$$t"' EXIT && \
	$(CC) $(filter-out $(PTT_DEPFLAGS),$(CFLAGS)) -o $$t/gen $(1) && \
	$$t/gen >$$t/out && gofmt $$t/out >$$t/out.go && \
	{ cmp -s $$t/out.go $(2) || mv -f $$t/out.go $(2); }
