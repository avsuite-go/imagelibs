// Ported to Go from libjpeg-turbo 3.2.2: src/jidctint.c, src/jidctred.c
//
// Copyright (C) 1991-1998, Thomas G. Lane.
// Modification developed 2002-2018 by Guido Vollbeding.
// Copyright (C) 2015, 2020, 2022, 2026, D. R. Commander.
// Copyright (C) 1994-1998, Thomas G. Lane.
// Copyright (C) 2015, 2022, 2026, D. R. Commander.
// Go port: Copyright (C) 2026, the imagelibs authors. This file is an altered version of the originals.
// For conditions of distribution and use, see the LICENSE file.

package jpeg

// The functions of this file transform one row or column of coefficients to a number of samples that is different
// from 8. All constants are multiples of 1/8192. The first input value is already multiplied by 8192 and contains the
// value for correct rounding. The caller divides the results.
//
// The parameters are the same for all functions: in holds the coefficients, out gets the samples.

// idct2 transforms coefficients to 2 samples. The results are 4 times larger than those of the other functions.
func idct2(in *[8]int, out *[16]int) {
	tmp10 := in[0] << 2
	tmp0 := in[7]*-5906 + in[5]*6967 + in[3]*-10426 + in[1]*29692
	out[0] = tmp10 + tmp0
	out[1] = tmp10 - tmp0
}

// idct3 transforms coefficients to 3 samples.
func idct3(in *[8]int, out *[16]int) {
	tmp0 := in[0]
	tmp2 := in[2]
	tmp12 := tmp2 * 5793
	tmp10 := tmp0 + tmp12
	tmp2 = tmp0 - tmp12 - tmp12
	tmp12 = in[1]
	tmp0 = tmp12 * 10033
	out[0] = tmp10 + tmp0
	out[2] = tmp10 - tmp0
	out[1] = tmp2
}

// idct4 transforms coefficients to 4 samples. The results are 2 times larger than those of the other functions.
func idct4(in *[8]int, out *[16]int) {
	tmp0 := in[0] << 1
	tmp2 := in[2]*15137 + in[6]*-6270
	tmp10 := tmp0 + tmp2
	tmp12 := tmp0 - tmp2
	z1 := in[7]
	z2 := in[5]
	z3 := in[3]
	z4 := in[1]
	tmp0 = z1*-1730 + z2*11893 + z3*-17799 + z4*8697
	tmp2 = z1*-4176 + z2*-4926 + z3*7373 + z4*20995
	out[0] = tmp10 + tmp2
	out[3] = tmp10 - tmp2
	out[1] = tmp12 + tmp0
	out[2] = tmp12 - tmp0
}

// idct5 transforms coefficients to 5 samples.
func idct5(in *[8]int, out *[16]int) {
	tmp12 := in[0]
	tmp0 := in[2]
	tmp1 := in[4]
	z1 := (tmp0 + tmp1) * 6476
	z2 := (tmp0 - tmp1) * 2896
	z3 := tmp12 + z2
	tmp10 := z3 + z1
	tmp11 := z3 - z1
	tmp12 -= z2 << 2
	z2 = in[1]
	z3 = in[3]
	z1 = (z2 + z3) * 6810
	tmp0 = z1 + z2*4209
	tmp1 = z1 - z3*17828
	out[0] = tmp10 + tmp0
	out[4] = tmp10 - tmp0
	out[1] = tmp11 + tmp1
	out[3] = tmp11 - tmp1
	out[2] = tmp12
}

// idct6 transforms coefficients to 6 samples.
func idct6(in *[8]int, out *[16]int) {
	tmp0 := in[0]
	tmp2 := in[4]
	tmp10 := tmp2 * 5793
	tmp1 := tmp0 + tmp10
	tmp11 := tmp0 - tmp10 - tmp10
	tmp10 = in[2]
	tmp0 = tmp10 * 10033
	tmp10 = tmp1 + tmp0
	tmp12 := tmp1 - tmp0
	z1 := in[1]
	z2 := in[3]
	z3 := in[5]
	tmp1 = (z1 + z3) * 2998
	tmp0 = tmp1 + (z1+z2)<<constBits
	tmp2 = tmp1 + (z3-z2)<<constBits
	tmp1 = (z1 - z2 - z3) << constBits
	out[0] = tmp10 + tmp0
	out[5] = tmp10 - tmp0
	out[1] = tmp11 + tmp1
	out[4] = tmp11 - tmp1
	out[2] = tmp12 + tmp2
	out[3] = tmp12 - tmp2
}

// idct7 transforms coefficients to 7 samples.
func idct7(in *[8]int, out *[16]int) {
	tmp13 := in[0]
	z1 := in[2]
	z2 := in[4]
	z3 := in[6]
	tmp10 := (z2 - z3) * 7223
	tmp12 := (z1 - z2) * 2578
	tmp11 := tmp10 + tmp12 + tmp13 - z2*15083
	tmp0 := z1 + z3
	z2 -= tmp0
	tmp0 = tmp0*10438 + tmp13
	tmp10 += tmp0 - z3*637
	tmp12 += tmp0 - z1*20239
	tmp13 += z2 * 11585
	z1 = in[1]
	z2 = in[3]
	z3 = in[5]
	tmp1 := (z1 + z2) * 7663
	tmp2 := (z1 - z2) * 1395
	tmp0 = tmp1 - tmp2
	tmp1 += tmp2
	tmp2 = (z2 + z3) * -11295
	tmp1 += tmp2
	z2 = (z1 + z3) * 5027
	tmp0 += z2
	tmp2 += z2 + z3*15326
	out[0] = tmp10 + tmp0
	out[6] = tmp10 - tmp0
	out[1] = tmp11 + tmp1
	out[5] = tmp11 - tmp1
	out[2] = tmp12 + tmp2
	out[4] = tmp12 - tmp2
	out[3] = tmp13
}

// idct9 transforms coefficients to 9 samples.
func idct9(in *[8]int, out *[16]int) {
	tmp0 := in[0]
	z1 := in[2]
	z2 := in[4]
	z3 := in[6]
	tmp3 := z3 * 5793
	tmp1 := tmp0 + tmp3
	tmp2 := tmp0 - tmp3 - tmp3
	tmp0 = (z1 - z2) * 5793
	tmp11 := tmp2 + tmp0
	tmp14 := tmp2 - tmp0 - tmp0
	tmp0 = (z1 + z2) * 10887
	tmp2 = z1 * 8875
	tmp3 = z2 * 2012
	tmp10 := tmp1 + tmp0 - tmp3
	tmp12 := tmp1 - tmp0 + tmp2
	tmp13 := tmp1 - tmp2 + tmp3
	z1 = in[1]
	z2 = in[3]
	z3 = in[5]
	z4 := in[7]
	z2 = z2 * -10033
	tmp2 = (z1 + z3) * 7447
	tmp3 = (z1 + z4) * 3962
	tmp0 = tmp2 + tmp3 - z2
	tmp1 = (z3 - z4) * 11409
	tmp2 += z2 - tmp1
	tmp3 += z2 + tmp1
	tmp1 = (z1 - z3 - z4) * 10033
	out[0] = tmp10 + tmp0
	out[8] = tmp10 - tmp0
	out[1] = tmp11 + tmp1
	out[7] = tmp11 - tmp1
	out[2] = tmp12 + tmp2
	out[6] = tmp12 - tmp2
	out[3] = tmp13 + tmp3
	out[5] = tmp13 - tmp3
	out[4] = tmp14
}

// idct10 transforms coefficients to 10 samples.
func idct10(in *[8]int, out *[16]int) {
	z3 := in[0]
	z4 := in[4]
	z1 := z4 * 9373
	z2 := z4 * 3580
	tmp10 := z3 + z1
	tmp11 := z3 - z2
	tmp22 := z3 - (z1-z2)<<1
	z2 = in[2]
	z3 = in[6]
	z1 = (z2 + z3) * 6810
	tmp12 := z1 + z2*4209
	tmp13 := z1 - z3*17828
	tmp20 := tmp10 + tmp12
	tmp24 := tmp10 - tmp12
	tmp21 := tmp11 + tmp13
	tmp23 := tmp11 - tmp13
	z1 = in[1]
	z2 = in[3]
	z3 = in[5]
	z3 = z3 << constBits
	z4 = in[7]
	tmp11 = z2 + z4
	tmp13 = z2 - z4
	tmp12 = tmp13 * 2531
	z2 = tmp11 * 7791
	z4 = z3 + tmp12
	tmp10 = z1*11443 + z2 + z4
	tmp14 := z1*1812 - z2 + z4
	z2 = tmp11 * 4815
	z4 = z3 - tmp12 - tmp13<<(constBits-1)
	tmp12 = (z1-tmp13)<<constBits - z3
	tmp11 = z1*10323 - z2 - z4
	tmp13 = z1*5260 - z2 + z4
	out[0] = tmp20 + tmp10
	out[9] = tmp20 - tmp10
	out[1] = tmp21 + tmp11
	out[8] = tmp21 - tmp11
	out[2] = tmp22 + tmp12
	out[7] = tmp22 - tmp12
	out[3] = tmp23 + tmp13
	out[6] = tmp23 - tmp13
	out[4] = tmp24 + tmp14
	out[5] = tmp24 - tmp14
}

// idct11 transforms coefficients to 11 samples.
func idct11(in *[8]int, out *[16]int) {
	tmp10 := in[0]
	z1 := in[2]
	z2 := in[4]
	z3 := in[6]
	tmp20 := (z2 - z3) * 20862
	tmp23 := (z2 - z1) * 3529
	z4 := z1 + z3
	tmp24 := z4 * -9467
	z4 -= z2
	tmp25 := tmp10 + z4*11116
	tmp21 := tmp20 + tmp23 + tmp25 - z2*14924
	tmp20 += tmp25 + z3*17333
	tmp23 += tmp25 - z1*12399
	tmp24 += tmp25
	tmp22 := tmp24 - z3*6461
	tmp24 += z2*15929 - z1*11395
	tmp25 = tmp10 - z4*11585
	z1 = in[1]
	z2 = in[3]
	z3 = in[5]
	z4 = in[7]
	tmp11 := z1 + z2
	tmp14 := (tmp11 + z3 + z4) * 3264
	tmp11 = tmp11 * 7274
	tmp12 := (z1 + z3) * 5492
	tmp13 := tmp14 + (z1+z4)*3000
	tmp10 = tmp11 + tmp12 + tmp13 - z1*7562
	z1 = tmp14 - (z2+z3)*9527
	tmp11 += z1 + z2*16984
	tmp12 += z1 - z3*9766
	z1 = (z2 + z4) * -14731
	tmp11 += z1
	tmp13 += z1 + z4*17223
	tmp14 += z2*-12019 + z3*8203 - z4*13802
	out[0] = tmp20 + tmp10
	out[10] = tmp20 - tmp10
	out[1] = tmp21 + tmp11
	out[9] = tmp21 - tmp11
	out[2] = tmp22 + tmp12
	out[8] = tmp22 - tmp12
	out[3] = tmp23 + tmp13
	out[7] = tmp23 - tmp13
	out[4] = tmp24 + tmp14
	out[6] = tmp24 - tmp14
	out[5] = tmp25
}

// idct12 transforms coefficients to 12 samples.
func idct12(in *[8]int, out *[16]int) {
	z3 := in[0]
	z4 := in[4]
	z4 = z4 * 10033
	tmp10 := z3 + z4
	tmp11 := z3 - z4
	z1 := in[2]
	z4 = z1 * 11190
	z1 = z1 << constBits
	z2 := in[6]
	z2 = z2 << constBits
	tmp12 := z1 - z2
	tmp21 := z3 + tmp12
	tmp24 := z3 - tmp12
	tmp12 = z4 + z2
	tmp20 := tmp10 + tmp12
	tmp25 := tmp10 - tmp12
	tmp12 = z4 - z1 - z2
	tmp22 := tmp11 + tmp12
	tmp23 := tmp11 - tmp12
	z1 = in[1]
	z2 = in[3]
	z3 = in[5]
	z4 = in[7]
	tmp11 = z2 * 10703
	tmp14 := z2 * -4433
	tmp10 = z1 + z3
	tmp15 := (tmp10 + z4) * 7053
	tmp12 = tmp15 + tmp10*2139
	tmp10 = tmp12 + tmp11 + z1*2295
	tmp13 := (z3 + z4) * -8565
	tmp12 += tmp13 + tmp14 - z3*12112
	tmp13 += tmp15 - tmp11 + z4*12998
	tmp15 += tmp14 - z1*5540 - z4*16244
	z1 -= z4
	z2 -= z3
	z3 = (z1 + z2) * 4433
	tmp11 = z3 + z1*6270
	tmp14 = z3 - z2*15137
	out[0] = tmp20 + tmp10
	out[11] = tmp20 - tmp10
	out[1] = tmp21 + tmp11
	out[10] = tmp21 - tmp11
	out[2] = tmp22 + tmp12
	out[9] = tmp22 - tmp12
	out[3] = tmp23 + tmp13
	out[8] = tmp23 - tmp13
	out[4] = tmp24 + tmp14
	out[7] = tmp24 - tmp14
	out[5] = tmp25 + tmp15
	out[6] = tmp25 - tmp15
}

// idct13 transforms coefficients to 13 samples.
func idct13(in *[8]int, out *[16]int) {
	z1 := in[0]
	z2 := in[2]
	z3 := in[4]
	z4 := in[6]
	tmp10 := z3 + z4
	tmp11 := z3 - z4
	tmp12 := tmp10 * 9465
	tmp13 := tmp11*793 + z1
	tmp20 := z2*11249 + tmp12 + tmp13
	tmp22 := z2*4108 - tmp12 + tmp13
	tmp12 = tmp10 * 2592
	tmp13 = tmp11*3989 + z1
	tmp21 := z2*8672 - tmp12 + tmp13
	tmp25 := z2*-10258 + tmp12 + tmp13
	tmp12 = tmp10 * 3570
	tmp13 = tmp11*7678 - z1
	tmp23 := z2*-1396 - tmp12 - tmp13
	tmp24 := z2*-6581 + tmp12 - tmp13
	tmp26 := (tmp11-z2)*11585 + z1
	z1 = in[1]
	z2 = in[3]
	z3 = in[5]
	z4 = in[7]
	tmp11 = (z1 + z2) * 10832
	tmp12 = (z1 + z3) * 9534
	tmp15 := z1 + z4
	tmp13 = tmp15 * 7682
	tmp10 = tmp11 + tmp12 + tmp13 - z1*16549
	tmp14 := (z2 + z3) * -2773
	tmp11 += tmp14 + z2*6859
	tmp12 += tmp14 - z3*12879
	tmp14 = (z2 + z4) * -9534
	tmp11 += tmp14
	tmp13 += tmp14 + z4*18068
	tmp14 = (z3 + z4) * -5384
	tmp12 += tmp14
	tmp13 += tmp14
	tmp15 = tmp15 * 2773
	tmp14 = tmp15 + z1*2611 - z2*3818
	z1 = (z3 - z2) * 7682
	tmp14 += z1
	tmp15 += z1 + z3*3150 - z4*14273
	out[0] = tmp20 + tmp10
	out[12] = tmp20 - tmp10
	out[1] = tmp21 + tmp11
	out[11] = tmp21 - tmp11
	out[2] = tmp22 + tmp12
	out[10] = tmp22 - tmp12
	out[3] = tmp23 + tmp13
	out[9] = tmp23 - tmp13
	out[4] = tmp24 + tmp14
	out[8] = tmp24 - tmp14
	out[5] = tmp25 + tmp15
	out[7] = tmp25 - tmp15
	out[6] = tmp26
}

// idct14 transforms coefficients to 14 samples.
func idct14(in *[8]int, out *[16]int) {
	z1 := in[0]
	z4 := in[4]
	z2 := z4 * 10438
	z3 := z4 * 2578
	z4 = z4 * 7223
	tmp10 := z1 + z2
	tmp11 := z1 + z3
	tmp12 := z1 - z4
	tmp23 := z1 - (z2+z3-z4)<<1
	z1 = in[2]
	z2 = in[6]
	z3 = (z1 + z2) * 9058
	tmp13 := z3 + z1*2237
	tmp14 := z3 - z2*14084
	tmp15 := z1*5027 - z2*11295
	tmp20 := tmp10 + tmp13
	tmp26 := tmp10 - tmp13
	tmp21 := tmp11 + tmp14
	tmp25 := tmp11 - tmp14
	tmp22 := tmp12 + tmp15
	tmp24 := tmp12 - tmp15
	z1 = in[1]
	z2 = in[3]
	z3 = in[5]
	z4 = in[7]
	z4 = z4 << constBits
	tmp14 = z1 + z3
	tmp11 = (z1 + z2) * 10935
	tmp12 = tmp14 * 9810
	tmp10 = tmp11 + tmp12 + z4 - z1*9232
	tmp14 = tmp14 * 6164
	tmp16 := tmp14 - z1*8693
	z1 -= z2
	tmp15 = z1*3826 - z4
	tmp16 += tmp15
	tmp13 = (z2+z3)*-1297 - z4
	tmp11 += tmp13 - z2*3474
	tmp12 += tmp13 - z3*19447
	tmp13 = (z3 - z2) * 11512
	tmp14 += tmp13 + z4 - z3*13850
	tmp15 += tmp13 + z2*5529
	tmp13 = (z1-z3)<<constBits + z4
	out[0] = tmp20 + tmp10
	out[13] = tmp20 - tmp10
	out[1] = tmp21 + tmp11
	out[12] = tmp21 - tmp11
	out[2] = tmp22 + tmp12
	out[11] = tmp22 - tmp12
	out[3] = tmp23 + tmp13
	out[10] = tmp23 - tmp13
	out[4] = tmp24 + tmp14
	out[9] = tmp24 - tmp14
	out[5] = tmp25 + tmp15
	out[8] = tmp25 - tmp15
	out[6] = tmp26 + tmp16
	out[7] = tmp26 - tmp16
}

// idct15 transforms coefficients to 15 samples.
func idct15(in *[8]int, out *[16]int) {
	z1 := in[0]
	z2 := in[2]
	z3 := in[4]
	z4 := in[6]
	tmp10 := z4 * 3580
	tmp11 := z4 * 9373
	tmp12 := z1 - tmp10
	tmp13 := z1 + tmp11
	z1 -= (tmp11 - tmp10) << 1
	z4 = z2 - z3
	z3 += z2
	tmp10 = z3 * 10958
	tmp11 = z4 * 374
	z2 = z2 * 11795
	tmp20 := tmp13 + tmp10 + tmp11
	tmp23 := tmp12 - tmp10 + tmp11 + z2
	tmp10 = z3 * 4482
	tmp11 = z4 * 3271
	tmp25 := tmp13 - tmp10 - tmp11
	tmp26 := tmp12 + tmp10 - tmp11 - z2
	tmp10 = z3 * 6476
	tmp11 = z4 * 2896
	tmp21 := tmp12 + tmp10 + tmp11
	tmp24 := tmp13 - tmp10 + tmp11
	tmp11 += tmp11
	tmp22 := z1 + tmp11
	tmp27 := z1 - tmp11 - tmp11
	z1 = in[1]
	z2 = in[3]
	z4 = in[5]
	z3 = z4 * 10033
	z4 = in[7]
	tmp13 = z2 - z4
	tmp15 := (z1 + tmp13) * 6810
	tmp11 = tmp15 + z1*4209
	tmp14 := tmp15 - tmp13*17828
	tmp13 = z2 * -6810
	tmp15 = z2 * -11018
	z2 = z1 - z4
	tmp12 = z3 + z2*11522
	tmp10 = tmp12 + z4*20131 - tmp15
	tmp16 := tmp12 - z1*9113 + tmp13
	tmp12 = z2*10033 - z3
	z2 = (z1 + z4) * 4712
	tmp13 += z2 + z1*3897 - z3
	tmp15 += z2 - z4*7121 + z3
	out[0] = tmp20 + tmp10
	out[14] = tmp20 - tmp10
	out[1] = tmp21 + tmp11
	out[13] = tmp21 - tmp11
	out[2] = tmp22 + tmp12
	out[12] = tmp22 - tmp12
	out[3] = tmp23 + tmp13
	out[11] = tmp23 - tmp13
	out[4] = tmp24 + tmp14
	out[10] = tmp24 - tmp14
	out[5] = tmp25 + tmp15
	out[9] = tmp25 - tmp15
	out[6] = tmp26 + tmp16
	out[8] = tmp26 - tmp16
	out[7] = tmp27
}

// idct16 transforms coefficients to 16 samples.
func idct16(in *[8]int, out *[16]int) {
	tmp0 := in[0]
	z1 := in[4]
	tmp1 := z1 * 10703
	tmp2 := z1 * 4433
	tmp10 := tmp0 + tmp1
	tmp11 := tmp0 - tmp1
	tmp12 := tmp0 + tmp2
	tmp13 := tmp0 - tmp2
	z1 = in[2]
	z2 := in[6]
	z3 := z1 - z2
	z4 := z3 * 2260
	z3 = z3 * 11363
	tmp0 = z3 + z2*20995
	tmp1 = z4 + z1*7373
	tmp2 = z3 - z1*4926
	tmp3 := z4 - z2*4176
	tmp20 := tmp10 + tmp0
	tmp27 := tmp10 - tmp0
	tmp21 := tmp12 + tmp1
	tmp26 := tmp12 - tmp1
	tmp22 := tmp13 + tmp2
	tmp25 := tmp13 - tmp2
	tmp23 := tmp11 + tmp3
	tmp24 := tmp11 - tmp3
	z1 = in[1]
	z2 = in[3]
	z3 = in[5]
	z4 = in[7]
	tmp11 = z1 + z3
	tmp1 = (z1 + z2) * 11086
	tmp2 = tmp11 * 10217
	tmp3 = (z1 + z4) * 8956
	tmp10 = (z1 - z4) * 7350
	tmp11 = tmp11 * 5461
	tmp12 = (z1 - z2) * 3363
	tmp0 = tmp1 + tmp2 + tmp3 - z1*18730
	tmp13 = tmp10 + tmp11 + tmp12 - z1*15038
	z1 = (z2 + z3) * 1136
	tmp1 += z1 + z2*589
	tmp2 += z1 - z3*9222
	z1 = (z3 - z2) * 11529
	tmp11 += z1 - z3*6278
	tmp12 += z1 + z2*16154
	z2 += z4
	z1 = z2 * -5461
	tmp1 += z1
	tmp3 += z1 + z4*8728
	z2 = z2 * -10217
	tmp10 += z2 + z4*25733
	tmp12 += z2
	z2 = (z3 + z4) * -11086
	tmp2 += z2
	tmp3 += z2
	z2 = (z4 - z3) * 3363
	tmp10 += z2
	tmp11 += z2
	out[0] = tmp20 + tmp0
	out[15] = tmp20 - tmp0
	out[1] = tmp21 + tmp1
	out[14] = tmp21 - tmp1
	out[2] = tmp22 + tmp2
	out[13] = tmp22 - tmp2
	out[3] = tmp23 + tmp3
	out[12] = tmp23 - tmp3
	out[4] = tmp24 + tmp10
	out[11] = tmp24 - tmp10
	out[5] = tmp25 + tmp11
	out[10] = tmp25 - tmp11
	out[6] = tmp26 + tmp12
	out[9] = tmp26 - tmp12
	out[7] = tmp27 + tmp13
	out[8] = tmp27 - tmp13
}
