package media

import (
	"encoding/binary"
	"runtime"
	"unsafe"
)

type mfGUID struct {
	Data1 uint32
	Data2 uint16
	Data3 uint16
	Data4 [8]byte
}

// MFTEnumEx in mfapi.h takes its 16-byte category GUID by value. Windows x64
// passes a 16-byte-aligned caller copy pointer in RCX, while Windows ARM64
// splits 16-byte composites across X0 and X1 and shifts the remaining five
// parameters into X2 through X6.
func callMFTEnumExForArch(
	goarch string,
	call func(a ...uintptr) (uintptr, uintptr, error),
	category mfGUID,
	flags uintptr,
	input unsafe.Pointer,
	output unsafe.Pointer,
	activates *uintptr,
	count *uint32,
) uintptr {
	const eNotImpl uintptr = 0x80004001
	if goarch != "amd64" && goarch != "arm64" {
		return eNotImpl
	}

	// Indirect calls via a function value do not trigger the compiler's
	// //go:uintptrescapes handling on (*syscall.LazyProc).Call, so stack growth
	// inside LazyProc.Call/Find could relocate stack-allocated buffers while
	// their raw uintptr addresses sit in the call slice. Pin every Go pointer
	// (forcing heap escape + stable address) for the duration of the call.
	var pinner runtime.Pinner
	defer pinner.Unpin()
	if input != nil {
		pinner.Pin(input)
	}
	if output != nil {
		pinner.Pin(output)
	}
	if activates != nil {
		pinner.Pin(activates)
	}
	if count != nil {
		pinner.Pin(count)
	}

	switch goarch {
	case "amd64":
		var storage [31]byte
		pinner.Pin(&storage)
		base := unsafe.Pointer(&storage[0])
		aligned := unsafe.Add(base, -uintptr(base)&15)
		*(*mfGUID)(aligned) = category
		hr, _, _ := call(
			uintptr(aligned),
			flags,
			uintptr(input),
			uintptr(output),
			uintptr(unsafe.Pointer(activates)),
			uintptr(unsafe.Pointer(count)),
		)
		return hr
	case "arm64":
		lo := uint64(category.Data1) | uint64(category.Data2)<<32 | uint64(category.Data3)<<48
		hi := binary.LittleEndian.Uint64(category.Data4[:])
		hr, _, _ := call(
			uintptr(lo),
			uintptr(hi),
			flags,
			uintptr(input),
			uintptr(output),
			uintptr(unsafe.Pointer(activates)),
			uintptr(unsafe.Pointer(count)),
		)
		return hr
	default:
		return eNotImpl
	}
}
