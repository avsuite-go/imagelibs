// SPDX-License-Identifier: BSD-3-Clause
// Copyright (c) Contributors to the OpenEXR Project.
//
// Ported from OpenEXR 3.5.5: src/lib/OpenEXRCore/openexr_errors.h

package openexr

import "errors"

var (
	// ErrCorrupt tells that the file is damaged.
	ErrCorrupt = errors.New("openexr: the file is damaged")
	// ErrUnsupported tells that the file is correct, but has contents that the module cannot read.
	ErrUnsupported = errors.New("openexr: the module does not support this")
	// ErrLimit tells that the picture is larger than the limits in [Options].
	ErrLimit = errors.New("openexr: the picture is larger than the limit")
	// ErrInvalid tells that the parameters of the caller are not correct.
	ErrInvalid = errors.New("openexr: the parameters are not correct")
)
