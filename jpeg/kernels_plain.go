package jpeg

// interpolateH2V1 is the loop of smoothH2V1.
//
// Parameters: out gets the samples; in holds the input samples.
func interpolateH2V1[S sample](out, in []S) { interpolateH2V1Plain(out, in) }

// interpolateH2V2 is the loop of smoothH2V2.
//
// Parameters: out gets the samples; near and far are the nearest and the second nearest input row.
func interpolateH2V2[S sample](out, near, far []S) { interpolateH2V2Plain(out, near, far) }

// yccRowToRGB converts the first pixels of a row from YCbCr to RGB and returns their number.
//
// Parameters: dst gets the pixels; y, cb and cr are the components; center is the middle sample value.
func yccRowToRGB[S sample](dst, y, cb, cr []S, center int) int { return 0 }
