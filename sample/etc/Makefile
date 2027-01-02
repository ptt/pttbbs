SUBDIR=	chess
BBSHOME?=$(HOME)
TARGET=$(BBSHOME)/etc/
FILES=	Welcome		Welcome_login	\
	Logout		goodbye		bad_host 	today_boring	\
	reg/sign_up	reg/accepted	reg/verification	\
	reg/recover	reg/recover_id	register.svc.conf	reg.sms.notes \
	feast		sysop		banip.conf	\
	ve.hlp		\
	editable	expire2.conf	report.conf	domain_name_query.cidr	\
	passwdchanged	emailchanged	\
	email/contact	email/auto_approve	email/auto_approve.notice \
	posts/spam_ban	mails/spam_ban	\
	posts/violatelaw	mails/violatelaw

all:

install_sub:
	@for i in $(SUBDIR); do\
		cd $$i;\
		$(MAKE) BBSHOME=$(BBSHOME) install;\
		cd ..;\
	done

install: install_sub
	install -d $(TARGET)
	@# A file the site has (maybe changed) is kept: only missing ones go in.
	@for f in $(FILES); do \
		[ -e $(TARGET)$$f ] || (install -d $$(dirname $(TARGET)$$f) && install -c -m 644 $$f $(TARGET)$$f) || exit 1; \
	done
