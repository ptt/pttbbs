module viewdir

go 1.23.0

require (
	golang.org/x/term v0.34.0
	bof-site v0.0.0
	bof v0.0.0
)

require (
	golang.org/x/sys v0.35.0 // indirect
	golang.org/x/text v0.28.0 // indirect
)

replace bof => ../../bof

replace bof-site => ../../site
