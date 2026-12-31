//go:build !recognize

package facerec

// Supported reports whether this build can compute face embeddings. It is
// false unless the binary was built with -tags recognize.
const Supported = false

// New reports that face recognition is unavailable in this build.
func New(Config) (Recognizer, error) { return nil, ErrUnsupported }
