package lcms

// Version is the level of ICC format supported, encoded as in the C
// implementation's LCMS_VERSION (2.20 -> 2200).
const Version = 2200

// GetEncodedCMMVersion mirrors cmsGetEncodedCMMversion.
func GetEncodedCMMVersion() int { return Version }
