module rotatelog

go 1.25

require (
	bof v0.0.0
	bof-site v0.0.0
	github.com/klauspost/compress v1.20.2
)

require golang.org/x/text v0.28.0 // indirect

replace bof => ../../bof

replace bof-site => ../../site
