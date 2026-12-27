package finding

import (
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
)

// fingerprintVersion changes when the same finding would get another
// fingerprint, so that old and new values never mix unnoticed.
const fingerprintVersion = "brasa-finding-1"

// Fingerprint identifies the code behind a finding: rule, module, function and
// stack excerpt. File, line, shares and samples are left out, because they
// change between deploys and services.
//
// An unknown module is replaced by the service, under another tag, so that a
// service can never be confused with a module of the same name.
//
// Every field is preceded by its length. Without that, moving a character from
// one field to the next would give the same bytes.
func Fingerprint(f Finding) string {
	h := sha256.New()
	write := func(field string) {
		var size [8]byte
		binary.BigEndian.PutUint64(size[:], uint64(len(field)))
		h.Write(size[:])
		h.Write([]byte(field))
	}
	write(fingerprintVersion)
	write(string(f.Rule))
	if f.Module != "" {
		write("module")
		write(f.Module)
	} else {
		write("service")
		write(f.Service)
	}
	write(f.Function)
	for _, function := range f.Stack {
		write(function)
	}
	return hex.EncodeToString(h.Sum(nil))
}
