// The Go side of the site: what connects bof to this BBS.
module bof-site

go 1.23.0

require (
	bof v0.0.0
	golang.org/x/text v0.28.0
)

replace bof => ../bof
