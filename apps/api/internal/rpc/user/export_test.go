package user

// ReadImageSize and DecodeBase64 let the tests in package user_test reach the
// image reader.
func ReadImageSize(b []byte) (width, height uint32, ok bool) {
	size, ok := readImageSize(b)
	return size.width, size.height, ok
}

var DecodeBase64 = decodeBase64
