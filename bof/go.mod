// The Go side of BoF: bof.svc.
module bof

go 1.23.0

require pttbbs v0.0.0

// The services, in this tree.
replace pttbbs => ../service
