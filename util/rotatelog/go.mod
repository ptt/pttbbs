module rotatelog

go 1.23.0

require (
	bof-site v0.0.0
	bof v0.0.0
	github.com/klauspost/compress v1.16.0
)

require golang.org/x/text v0.28.0 // indirect

replace bof => ../../bof

replace bof-site => ../../site
