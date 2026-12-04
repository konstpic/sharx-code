package service

import (
	"errors"
	"sync"
)

// The bootstrap supplies the subscription assembler from package sub. Both panel
// entry points run the same conversion and cannot build overlapping shadow data.
var bundleConversion struct {
	sync.Mutex
	run func() (any, error)
}

func SetBundleConversionHook(convert func() (any, error)) {
	bundleConversion.Lock()
	defer bundleConversion.Unlock()
	bundleConversion.run = convert
}
func ConvertBundleScheme() (any, error) {
	bundleConversion.Lock()
	defer bundleConversion.Unlock()
	if bundleConversion.run == nil {
		return nil, errors.New("package conversion is unavailable")
	}
	return bundleConversion.run()
}
