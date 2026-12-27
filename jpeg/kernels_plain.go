// Ported to Go from libjpeg-turbo 3.2.2: src/jidctint.c, src/jfdctint.c, src/jdcolor.c, src/jccolor.c
//
// Copyright (C) 1991-1998, Thomas G. Lane.
// Modification developed 2002-2018 by Guido Vollbeding.
// Copyright (C) 2015, 2020, 2022, 2026, D. R. Commander.
// Copyright (C) 1991-1996, Thomas G. Lane.
// Copyright (C) 2015, 2020, 2022, D. R. Commander.
// Copyright (C) 1991-1997, Thomas G. Lane.
// Modified 2011 by Guido Vollbeding.
// Copyright 2009 Pierre Ossman <ossman@cendio.se> for Cendio AB
// Copyright (C) 2009, 2011-2012, 2014-2015, 2022, 2024-2025, D. R. Commander.
// Copyright (C) 2013, Linaro Limited.
// Copyright (C) 2009-2012, 2015, 2022, 2024-2025, D. R. Commander.
// Go port: Copyright (C) 2026, the imagelibs authors. This file is an altered version of the originals.
// For conditions of distribution and use, see the LICENSE file.

//go:build !goexperiment.simd || !(amd64 || arm64)

package jpeg

// withVectorIDCT returns t, because there is no vector code for this processor.
//
// Parameters: t is the transform.
func withVectorIDCT[S sample](t *slowIDCT[S]) inverseDCT[S] { return t }

// withVectorFDCT returns t, because there is no vector code for this processor.
//
// Parameters: t is the transform; the quantization table is not necessary.
func withVectorFDCT[S sample](t *intFDCT[S, int16], _ *QuantTable) forwardDCT[S] { return t }

// yccRowToRGB converts the first pixels of a row from YCbCr to RGB with vector code and returns their number. There is
// no vector code for this processor.
func yccRowToRGB[S sample](_, _, _, _ []S) int { return 0 }

// rgbRowToYCC converts the first pixels of a row from RGB to YCbCr with vector code and returns their number. There is
// no vector code for this processor.
func rgbRowToYCC[S sample](_, _, _, _ []S) int { return 0 }
