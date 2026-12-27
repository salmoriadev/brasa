package verify

import "errors"

// ErrPatchInvalid means a diff could not be parsed or applied.
var ErrPatchInvalid = errors.New("patch is invalid or does not apply")
