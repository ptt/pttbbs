// The Go side of BoF: bof.svc.
module bof

go 1.23.0

require pttbbs v0.0.0

require golang.org/x/text v0.28.0 // indirect

// The services, in this tree.
replace pttbbs => ../service
