/*
 * Runs single functions of the C version of Little CMS, so that the tests can
 * compare the Go module with it. Binary data goes through stdin and stdout.
 * The TYPE_* format codes are plain numbers.
 *
 * Origin: golittlecms, scripts/oracle/harness.c, commit f6af7cfe (MIT License).
 * Build: lcms/reference.sh
 *
 * Commands:
 *   version
 *       Prints the encoded LCMS version (e.g. "2190").
 *
 *   xform <inProfile> <inFmt> <outProfile> <outFmt> <intent> <flags>
 *       Reads pixel buffer from stdin, writes transformed buffer to stdout.
 *       Profile arguments are file paths or builtins:
 *         *sRGB *Lab4 *Lab2 *XYZ *Gray22 *null *lin-rgb
 *
 *   curve-eval <16|f> <type> [params...]
 *       Builds a tone curve and evaluates stdin -> stdout.
 *       type != 0: parametric curve of that type with given params.
 *       type == 0: cmsBuildGamma(params[0]).
 *       Mode 16: uint16 little-endian in/out. Mode f: float32 in/out.
 *
 *   profile-info <profile>
 *       Prints parsed header fields and the tag directory as text.
 *
 *   profile-id <profile>
 *       Opens the profile, computes cmsMD5computeID, prints the 32-hex-char ID.
 *
 *   save-mem <profile>
 *       Opens the profile and writes cmsSaveProfileToMem bytes to stdout.
 *
 *   rewrite-tags <profile>
 *       Opens the profile and calls cmsReadTag on every tag in the directory,
 *       loading its cooked value. cmsSaveProfileToMem then re-serializes every
 *       successfully-read tag through its type handler (SaveTags writes cooked
 *       tags via WritePtr and blind-copies only never-read/unreadable ones), so
 *       the emitted bytes are byte-exact per-tag serialization targets for the
 *       Go tag-type handlers. (Reading-then-cmsWriteTag on the same profile is
 *       avoided deliberately: _cmsNewTag frees the just-read pointer before
 *       DupPtr, which is a use-after-free; simply reading is sufficient and
 *       safe because SaveTags re-cooks any loaded tag.)
 *
 *   blackpoint <profile> <intent> [src]
 *       Prints "X Y Z ok" for cmsDetectDestinationBlackPoint (or, with the
 *       trailing "src" argument, cmsDetectBlackPoint) of the profile at the
 *       given rendering intent. Used by the black-point differential tests.
 *
 *   interp-eval <16|f> <nInputs> <nOutputs> <flags> <nSamples0> [nSamples1 ...]
 *       Exercises the interpolation engine directly (cmsintrp.c). Reads the
 *       CLUT table from the head of stdin, then a stream of evaluation points
 *       until EOF, and writes the interpolated outputs.
 *         Table size    = product(nSamples[i]) * nOutputs entries.
 *         Entry/sample  = u16 little-endian (mode 16) or f32 little-endian (mode f).
 *         Each point    = nInputs samples in; nOutputs samples out.
 *       flags is the raw CMS_LERP_FLAGS_* bitfield (0, 0x0001 float, 0x0100
 *       trilinear); mode selects Lerp16 vs LerpFloat. nSamples count must equal
 *       nInputs. Host is assumed little-endian (matches the other commands).
 *
 *   unpack <16|f> <fmt> <nPixels> <stride>
 *       Runs the stock input pixel formatter for <fmt> per pixel over a stdin
 *       buffer; writes the internal working array (16 values/pixel) per pixel.
 *
 *   pack <16|f> <fmt> <nPixels> <stride> <outLen>
 *       Runs the stock output pixel formatter for <fmt> per pixel over stdin
 *       working arrays (16 values/pixel) into an outLen-byte buffer, dumped.
 *
 *   math <pow|exp|log>
 *       Reads float64 arguments from stdin and writes the float64 results.
 *       pow reads two arguments for each result.
 *
 * Exit codes: 0 ok, 1 usage error, 2 lcms failure.
 */

#include <stdio.h>
#include <stdlib.h>
#include <string.h>
#include "lcms2.h"
#include "lcms2_internal.h"

static void die(const char* msg)
{
    fprintf(stderr, "oracle: %s\n", msg);
    exit(2);
}

static void log_handler(cmsContext id, cmsUInt32Number code, const char* text)
{
    (void)id;
    fprintf(stderr, "oracle-lcms-error: %u %s\n", code, text);
}

static unsigned char* read_all_stdin(size_t* out_len)
{
    size_t cap = 1 << 16, len = 0, n;
    unsigned char* buf = malloc(cap);
    if (!buf) die("out of memory");
    while ((n = fread(buf + len, 1, cap - len, stdin)) > 0) {
        len += n;
        if (len == cap) {
            cap *= 2;
            buf = realloc(buf, cap);
            if (!buf) die("out of memory");
        }
    }
    if (ferror(stdin)) die("stdin read error");
    *out_len = len;
    return buf;
}

/* lcms has no public D65 constant; use the sRGB spec white point. */
static const cmsCIExyY* d65_xyY(void)
{
    static const cmsCIExyY d65 = { 0.3127, 0.3290, 1.0 };
    return &d65;
}

static cmsHPROFILE open_profile(const char* arg)
{
    cmsHPROFILE h = NULL;

    if (arg[0] == '*') {
        if (strcmp(arg, "*sRGB") == 0) h = cmsCreate_sRGBProfile();
        else if (strcmp(arg, "*Lab4") == 0) h = cmsCreateLab4Profile(NULL);
        else if (strcmp(arg, "*Lab2") == 0) h = cmsCreateLab2Profile(NULL);
        else if (strcmp(arg, "*XYZ") == 0) h = cmsCreateXYZProfile();
        else if (strcmp(arg, "*null") == 0) h = cmsCreateNULLProfile();
        else if (strcmp(arg, "*Gray22") == 0) {
            cmsToneCurve* g = cmsBuildGamma(NULL, 2.2);
            h = cmsCreateGrayProfile(cmsD50_xyY(), g);
            cmsFreeToneCurve(g);
        }
        else if (strcmp(arg, "*lin-rgb") == 0) {
            cmsToneCurve* lin = cmsBuildGamma(NULL, 1.0);
            cmsToneCurve* rgb[3] = { lin, lin, lin };
            cmsCIExyYTRIPLE srgb_prims = {
                {0.6400, 0.3300, 1.0}, {0.3000, 0.6000, 1.0}, {0.1500, 0.0600, 1.0}
            };
            h = cmsCreateRGBProfile(d65_xyY(), &srgb_prims, rgb);
            cmsFreeToneCurve(lin);
        }
        else die("unknown builtin profile");
    }
    else {
        h = cmsOpenProfileFromFile(arg, "r");
    }
    if (!h) die("cannot open profile");
    return h;
}

static size_t bytes_per_pixel(cmsUInt32Number fmt)
{
    size_t b = T_BYTES(fmt);
    if (b == 0) b = sizeof(double);           /* 0 encodes double in lcms */
    return b * (T_CHANNELS(fmt) + T_EXTRA(fmt));
}

static int cmd_xform(int argc, char** argv)
{
    if (argc != 6) return 1;
    cmsUInt32Number inFmt  = (cmsUInt32Number)strtoul(argv[1], NULL, 0);
    cmsUInt32Number outFmt = (cmsUInt32Number)strtoul(argv[3], NULL, 0);
    cmsUInt32Number intent = (cmsUInt32Number)strtoul(argv[4], NULL, 0);
    cmsUInt32Number flags  = (cmsUInt32Number)strtoul(argv[5], NULL, 0);

    cmsHPROFILE hIn  = open_profile(argv[0]);
    cmsHPROFILE hOut = open_profile(argv[2]);

    cmsHTRANSFORM xf = cmsCreateTransform(hIn, inFmt, hOut, outFmt, intent, flags);
    if (!xf) die("cannot create transform");

    size_t inLen;
    unsigned char* in = read_all_stdin(&inLen);
    size_t bppIn = bytes_per_pixel(inFmt), bppOut = bytes_per_pixel(outFmt);
    if (bppIn == 0 || inLen % bppIn != 0) die("stdin not a whole number of pixels");
    size_t nPix = inLen / bppIn;

    unsigned char* out = calloc(nPix ? nPix : 1, bppOut);
    if (!out) die("out of memory");

    cmsDoTransform(xf, in, out, (cmsUInt32Number)nPix);
    fwrite(out, 1, nPix * bppOut, stdout);

    cmsDeleteTransform(xf);
    cmsCloseProfile(hIn);
    cmsCloseProfile(hOut);
    free(in);
    free(out);
    return 0;
}

static int cmd_curve_eval(int argc, char** argv)
{
    if (argc < 2) return 1;
    int mode16 = strcmp(argv[0], "16") == 0;
    if (!mode16 && strcmp(argv[0], "f") != 0) return 1;
    int type = atoi(argv[1]);

    cmsFloat64Number params[10] = { 0 };
    int nparams = argc - 2;
    if (nparams > 10) return 1;
    for (int i = 0; i < nparams; i++) params[i] = strtod(argv[2 + i], NULL);

    cmsToneCurve* c;
    if (type == 0) {
        if (nparams != 1) return 1;
        c = cmsBuildGamma(NULL, params[0]);
    } else {
        c = cmsBuildParametricToneCurve(NULL, type, params);
    }
    if (!c) die("cannot build tone curve");

    size_t len;
    unsigned char* in = read_all_stdin(&len);

    if (mode16) {
        if (len % 2) die("stdin not whole uint16s");
        cmsUInt16Number* v = (cmsUInt16Number*)in;
        size_t n = len / 2;
        for (size_t i = 0; i < n; i++) v[i] = cmsEvalToneCurve16(c, v[i]);
        fwrite(v, 2, n, stdout);
    } else {
        if (len % 4) die("stdin not whole float32s");
        float* v = (float*)in;
        size_t n = len / 4;
        for (size_t i = 0; i < n; i++) v[i] = cmsEvalToneCurveFloat(c, v[i]);
        fwrite(v, 4, n, stdout);
    }
    cmsFreeToneCurve(c);
    free(in);
    return 0;
}

static int cmd_profile_info(int argc, char** argv)
{
    if (argc != 1) return 1;
    cmsHPROFILE h = open_profile(argv[0]);

    cmsUInt8Number id[16];
    cmsGetHeaderProfileID(h, id);

    printf("version %.2f\n", cmsGetProfileVersion(h));
    printf("deviceclass %08x\n", cmsGetDeviceClass(h));
    printf("colorspace %08x\n", cmsGetColorSpace(h));
    printf("pcs %08x\n", cmsGetPCS(h));
    printf("intent %u\n", cmsGetHeaderRenderingIntent(h));
    printf("flags %08x\n", cmsGetHeaderFlags(h));
    printf("manufacturer %08x\n", cmsGetHeaderManufacturer(h));
    printf("model %08x\n", cmsGetHeaderModel(h));
    {
        cmsUInt64Number attr = 0;
        cmsGetHeaderAttributes(h, &attr);
        printf("attributes %016llx\n", (unsigned long long)attr);
    }
    printf("id ");
    for (int i = 0; i < 16; i++) printf("%02x", id[i]);
    printf("\n");

    cmsInt32Number n = cmsGetTagCount(h);
    printf("tagcount %d\n", n);
    for (cmsInt32Number i = 0; i < n; i++) {
        cmsTagSignature sig = cmsGetTagSignature(h, (cmsUInt32Number)i);
        printf("tag %08x\n", sig);
    }
    cmsCloseProfile(h);
    return 0;
}

static int cmd_profile_id(int argc, char** argv)
{
    if (argc != 1) return 1;
    cmsHPROFILE h = open_profile(argv[0]);

    if (!cmsMD5computeID(h)) die("cannot compute profile ID");

    cmsUInt8Number id[16];
    cmsGetHeaderProfileID(h, id);
    for (int i = 0; i < 16; i++) printf("%02x", id[i]);
    printf("\n");

    cmsCloseProfile(h);
    return 0;
}

static int cmd_save_mem(int argc, char** argv)
{
    if (argc != 1) return 1;
    cmsHPROFILE h = open_profile(argv[0]);

    cmsUInt32Number needed = 0;
    if (!cmsSaveProfileToMem(h, NULL, &needed)) die("cannot size profile");

    unsigned char* mem = malloc(needed ? needed : 1);
    if (!mem) die("out of memory");
    if (!cmsSaveProfileToMem(h, mem, &needed)) die("cannot save profile");

    fwrite(mem, 1, needed, stdout);

    free(mem);
    cmsCloseProfile(h);
    return 0;
}

static int cmd_rewrite_tags(int argc, char** argv)
{
    if (argc != 1) return 1;
    cmsHPROFILE h = open_profile(argv[0]);

    cmsInt32Number n = cmsGetTagCount(h);

    /* Load the cooked value of every tag. SaveTags below re-serializes each
     * loaded tag through its type handler; tags that read back NULL stay as a
     * raw block copy. */
    for (cmsInt32Number i = 0; i < n; i++) {
        cmsTagSignature sig = cmsGetTagSignature(h, (cmsUInt32Number)i);
        (void) cmsReadTag(h, sig);
    }

    cmsUInt32Number needed = 0;
    if (!cmsSaveProfileToMem(h, NULL, &needed)) die("cannot size profile");

    unsigned char* mem = malloc(needed ? needed : 1);
    if (!mem) die("out of memory");
    if (!cmsSaveProfileToMem(h, mem, &needed)) die("cannot save profile");

    fwrite(mem, 1, needed, stdout);

    free(mem);
    cmsCloseProfile(h);
    return 0;
}

static int cmd_interp_eval(int argc, char** argv)
{
    if (argc < 5) return 1;
    int mode16 = strcmp(argv[0], "16") == 0;
    if (!mode16 && strcmp(argv[0], "f") != 0) return 1;

    cmsUInt32Number nInputs  = (cmsUInt32Number)strtoul(argv[1], NULL, 0);
    cmsUInt32Number nOutputs = (cmsUInt32Number)strtoul(argv[2], NULL, 0);
    cmsUInt32Number flags    = (cmsUInt32Number)strtoul(argv[3], NULL, 0);

    if (nInputs < 1 || nInputs > MAX_INPUT_DIMENSIONS) return 1;
    if ((cmsUInt32Number)(argc - 4) != nInputs) return 1;

    cmsUInt32Number nSamples[MAX_INPUT_DIMENSIONS];
    size_t tableEntries = 1;
    for (cmsUInt32Number i = 0; i < nInputs; i++) {
        nSamples[i] = (cmsUInt32Number)strtoul(argv[4 + i], NULL, 0);
        if (nSamples[i] < 1) return 1;
        tableEntries *= nSamples[i];
    }
    tableEntries *= nOutputs;

    size_t sampleSize = mode16 ? sizeof(cmsUInt16Number) : sizeof(cmsFloat32Number);
    size_t tableBytes = tableEntries * sampleSize;

    size_t len;
    unsigned char* in = read_all_stdin(&len);
    if (len < tableBytes) die("stdin shorter than declared CLUT table");

    const void* table = in;
    unsigned char* points = in + tableBytes;
    size_t pointsBytes = len - tableBytes;

    size_t inStride  = (size_t)nInputs * sampleSize;
    size_t outStride = (size_t)nOutputs * sampleSize;
    if (inStride == 0 || pointsBytes % inStride != 0)
        die("eval-point region not a whole number of points");
    size_t nPoints = pointsBytes / inStride;

    cmsInterpParams* p = _cmsComputeInterpParamsEx(NULL, nSamples, nInputs, nOutputs, table, flags);
    if (!p) die("cannot compute interp params");

    unsigned char* out = malloc(nPoints ? nPoints * outStride : 1);
    if (!out) die("out of memory");

    for (size_t i = 0; i < nPoints; i++) {
        if (mode16) {
            const cmsUInt16Number* ip = (const cmsUInt16Number*)(points + i * inStride);
            cmsUInt16Number* op = (cmsUInt16Number*)(out + i * outStride);
            p->Interpolation.Lerp16(ip, op, p);
        } else {
            const cmsFloat32Number* ip = (const cmsFloat32Number*)(points + i * inStride);
            cmsFloat32Number* op = (cmsFloat32Number*)(out + i * outStride);
            p->Interpolation.LerpFloat(ip, op, p);
        }
    }

    fwrite(out, 1, nPoints * outStride, stdout);

    _cmsFreeInterpParams(p);
    free(in);
    free(out);
    return 0;
}

/* blackpoint <profile> <intent> [src]
 *   Prints the destination black point XYZ (cmsDetectDestinationBlackPoint) as
 *   three space-separated doubles with full precision, plus the boolean result.
 *   When the optional third argument is the literal "src", the source black
 *   point (cmsDetectBlackPoint) is printed instead. This feeds the Go black
 *   point differential tests (see cnvrt_test.go / samp_test.go).
 */
static int cmd_blackpoint(int argc, char** argv)
{
    if (argc < 2) return 1;

    cmsHPROFILE h = open_profile(argv[0]);
    cmsUInt32Number intent = (cmsUInt32Number)strtoul(argv[1], NULL, 0);
    int src = (argc >= 3 && strcmp(argv[2], "src") == 0);

    cmsCIEXYZ black = { 0, 0, 0 };
    cmsBool ok;
    if (src)
        ok = cmsDetectBlackPoint(&black, h, intent, 0);
    else
        ok = cmsDetectDestinationBlackPoint(&black, h, intent, 0);

    cmsCloseProfile(h);

    printf("%.17g %.17g %.17g %d\n", black.X, black.Y, black.Z, ok ? 1 : 0);
    return 0;
}

// pack-unpack: exercise the pixel formatters (cmspack.c) directly.
//
//   unpack <16|f> <fmt> <nPixels> <stride>
//       Reads the raw input pixel buffer from stdin, runs the stock INPUT
//       formatter for <fmt> once per pixel (advancing the accumulator by the
//       returned pointer), and writes the internal working array for each
//       pixel to stdout: ORACLE_MAXCHANNELS values per pixel, zeroed before
//       each pixel, u16 little-endian (mode 16) or f32 little-endian (mode f).
//
//   pack <16|f> <fmt> <nPixels> <stride> <outLen>
//       Reads ORACLE_MAXCHANNELS working values per pixel from stdin (u16 or
//       f32), runs the stock OUTPUT formatter for <fmt> into an <outLen>-byte
//       zeroed buffer (advancing by the returned pointer), and writes the whole
//       buffer to stdout.
//
// Both set InputFormat == OutputFormat == fmt in the fake transform so that the
// formatters that (quirkily) read the other format field behave identically to
// the Go side, which does the same.

#define ORACLE_MAXCHANNELS 16

static int cmd_unpack(int argc, char** argv)
{
    if (argc < 4) return 1;
    int mode16 = strcmp(argv[0], "16") == 0;
    if (!mode16 && strcmp(argv[0], "f") != 0) return 1;

    cmsUInt32Number fmt     = (cmsUInt32Number)strtoul(argv[1], NULL, 0);
    cmsUInt32Number nPixels = (cmsUInt32Number)strtoul(argv[2], NULL, 0);
    cmsUInt32Number stride  = (cmsUInt32Number)strtoul(argv[3], NULL, 0);

    cmsUInt32Number flags = mode16 ? CMS_PACK_FLAGS_16BITS : CMS_PACK_FLAGS_FLOAT;
    cmsFormatter fmtr = _cmsGetFormatter(NULL, fmt, cmsFormatterInput, flags);
    if (fmtr.Fmt16 == NULL) die("no input formatter for format");

    _cmsTRANSFORM xform;
    memset(&xform, 0, sizeof(xform));
    xform.InputFormat  = fmt;
    xform.OutputFormat = fmt;

    size_t len;
    unsigned char* in = read_all_stdin(&len);
    unsigned char* ptr = in;

    for (cmsUInt32Number p = 0; p < nPixels; p++) {
        if (mode16) {
            cmsUInt16Number wIn[ORACLE_MAXCHANNELS];
            memset(wIn, 0, sizeof(wIn));
            ptr = fmtr.Fmt16(&xform, wIn, ptr, stride);
            fwrite(wIn, sizeof(cmsUInt16Number), ORACLE_MAXCHANNELS, stdout);
        } else {
            cmsFloat32Number wIn[ORACLE_MAXCHANNELS];
            memset(wIn, 0, sizeof(wIn));
            ptr = fmtr.FmtFloat(&xform, wIn, ptr, stride);
            fwrite(wIn, sizeof(cmsFloat32Number), ORACLE_MAXCHANNELS, stdout);
        }
    }

    free(in);
    return 0;
}

static int cmd_pack(int argc, char** argv)
{
    if (argc < 5) return 1;
    int mode16 = strcmp(argv[0], "16") == 0;
    if (!mode16 && strcmp(argv[0], "f") != 0) return 1;

    cmsUInt32Number fmt     = (cmsUInt32Number)strtoul(argv[1], NULL, 0);
    cmsUInt32Number nPixels = (cmsUInt32Number)strtoul(argv[2], NULL, 0);
    cmsUInt32Number stride  = (cmsUInt32Number)strtoul(argv[3], NULL, 0);
    size_t outLen           = (size_t)strtoul(argv[4], NULL, 0);

    cmsUInt32Number flags = mode16 ? CMS_PACK_FLAGS_16BITS : CMS_PACK_FLAGS_FLOAT;
    cmsFormatter fmtr = _cmsGetFormatter(NULL, fmt, cmsFormatterOutput, flags);
    if (fmtr.Fmt16 == NULL) die("no output formatter for format");

    _cmsTRANSFORM xform;
    memset(&xform, 0, sizeof(xform));
    xform.InputFormat  = fmt;
    xform.OutputFormat = fmt;

    size_t len;
    unsigned char* in = read_all_stdin(&len);
    size_t need = (size_t)nPixels * ORACLE_MAXCHANNELS *
                  (mode16 ? sizeof(cmsUInt16Number) : sizeof(cmsFloat32Number));
    if (len < need) die("stdin shorter than declared working arrays");

    unsigned char* out = calloc(outLen ? outLen : 1, 1);
    if (!out) die("out of memory");
    unsigned char* ptr = out;

    for (cmsUInt32Number p = 0; p < nPixels; p++) {
        if (mode16) {
            cmsUInt16Number* wOut = (cmsUInt16Number*)(in + (size_t)p * ORACLE_MAXCHANNELS * sizeof(cmsUInt16Number));
            ptr = fmtr.Fmt16(&xform, wOut, ptr, stride);
        } else {
            cmsFloat32Number* wOut = (cmsFloat32Number*)(in + (size_t)p * ORACLE_MAXCHANNELS * sizeof(cmsFloat32Number));
            ptr = fmtr.FmtFloat(&xform, wOut, ptr, stride);
        }
    }

    fwrite(out, 1, outLen, stdout);

    free(in);
    free(out);
    return 0;
}

/*
 *   cam02 <forward|reverse> <Xw> <Yw> <Zw> <La> <Yb> <surround> <Dvalue>
 *       Reads binary float64 triples from stdin, writes binary float64 triples
 *       to stdout. forward: XYZ -> JCh. reverse: JCh -> XYZ.
 */
static int cmd_cam02(int argc, char** argv)
{
    if (argc < 8) return 1;

    int forward = (strcmp(argv[0], "forward") == 0);

    cmsViewingConditions vc;
    vc.whitePoint.X = atof(argv[1]);
    vc.whitePoint.Y = atof(argv[2]);
    vc.whitePoint.Z = atof(argv[3]);
    vc.La           = atof(argv[4]);
    vc.Yb           = atof(argv[5]);
    vc.surround     = (cmsUInt32Number)strtoul(argv[6], NULL, 0);
    vc.D_value      = atof(argv[7]);

    cmsHANDLE h = cmsCIECAM02Init(NULL, &vc);
    if (h == NULL) return 1;

    size_t len;
    unsigned char* in = read_all_stdin(&len);
    size_t n = len / 24;

    for (size_t i = 0; i < n; i++) {
        double* t = (double*)(in + i * 24);
        double o[3];
        if (forward) {
            cmsCIEXYZ xyz; cmsJCh jch;
            xyz.X = t[0]; xyz.Y = t[1]; xyz.Z = t[2];
            cmsCIECAM02Forward(h, &xyz, &jch);
            o[0] = jch.J; o[1] = jch.C; o[2] = jch.h;
        } else {
            cmsJCh jch; cmsCIEXYZ xyz;
            jch.J = t[0]; jch.C = t[1]; jch.h = t[2];
            cmsCIECAM02Reverse(h, &jch, &xyz);
            o[0] = xyz.X; o[1] = xyz.Y; o[2] = xyz.Z;
        }
        fwrite(o, sizeof(double), 3, stdout);
    }

    cmsCIECAM02Done(h);
    free(in);
    return 0;
}

/*
 *   detect-rgb-gamma <profile> <threshold>
 *       Prints cmsDetectRGBProfileGamma(profile, threshold) as a double.
 */
static int cmd_detect_rgb_gamma(int argc, char** argv)
{
    if (argc < 2) return 1;

    cmsHPROFILE h = open_profile(argv[0]);
    if (h == NULL) return 1;

    double thr = atof(argv[1]);
    double g = cmsDetectRGBProfileGamma(h, thr);
    cmsCloseProfile(h);

    printf("%.17g\n", g);
    return 0;
}

/*
 *   detect-tac <profile>
 *       Prints cmsDetectTAC(profile) as a double.
 */
static int cmd_detect_tac(int argc, char** argv)
{
    if (argc < 1) return 1;

    cmsHPROFILE h = open_profile(argv[0]);
    if (h == NULL) return 1;

    double d = cmsDetectTAC(h);
    cmsCloseProfile(h);

    printf("%.17g\n", d);
    return 0;
}

/*
 *   ps2 <csa|crd> <profile> <intent> <flags>
 *       Generates a PostScript ColorSpaceArray (csa) or ColorRenderingDictionary
 *       (crd) for the profile via cmsGetPostScriptCSA / cmsGetPostScriptCRD and
 *       writes the exact bytes to stdout. intent and flags are raw numeric
 *       INTENT_* / cmsFLAGS_* values (accepts 0x hex). Primary byte-for-byte
 *       differential source for the Go PostScript generator.
 */
static int cmd_ps2(int argc, char** argv)
{
    if (argc < 4) return 1;

    int isCSA = strcmp(argv[0], "csa") == 0;
    if (!isCSA && strcmp(argv[0], "crd") != 0) return 1;

    cmsHPROFILE h = open_profile(argv[1]);
    if (h == NULL) return 1;

    cmsUInt32Number intent = (cmsUInt32Number) strtoul(argv[2], NULL, 0);
    cmsUInt32Number flags  = (cmsUInt32Number) strtoul(argv[3], NULL, 0);

    cmsUInt32Number n;
    if (isCSA)
        n = cmsGetPostScriptCSA(NULL, h, intent, flags, NULL, 0);
    else
        n = cmsGetPostScriptCRD(NULL, h, intent, flags, NULL, 0);

    if (n == 0) {
        cmsCloseProfile(h);
        return 2;
    }

    char* buf = (char*) malloc(n);
    if (buf == NULL) {
        cmsCloseProfile(h);
        return 2;
    }

    if (isCSA)
        n = cmsGetPostScriptCSA(NULL, h, intent, flags, buf, n);
    else
        n = cmsGetPostScriptCRD(NULL, h, intent, flags, buf, n);

    fwrite(buf, 1, n, stdout);

    free(buf);
    cmsCloseProfile(h);
    return 0;
}

/*
 *   cube <file>
 *       Builds an RGB->RGB device-link profile from the .cube file at <file>
 *       via cmsCreateDeviceLinkFromCubeFile, creates a TYPE_RGB_FLT ->
 *       TYPE_RGB_FLT transform from it, transforms the float32 RGB triples read
 *       from stdin and writes the float32 RGB results to stdout. (The raw cube
 *       device link cannot be serialized as an ICC AToB tag on either side, so
 *       the differential runs the pipeline instead of comparing profile bytes.)
 */
static int cmd_cube(int argc, char** argv)
{
    if (argc != 1) return 1;

    cmsHPROFILE h = cmsCreateDeviceLinkFromCubeFile(argv[0]);
    if (h == NULL) return 2;

    cmsHTRANSFORM xf = cmsCreateTransform(h, TYPE_RGB_FLT, NULL, TYPE_RGB_FLT,
                                          INTENT_PERCEPTUAL, cmsFLAGS_NOCACHE);
    if (!xf) { cmsCloseProfile(h); die("cannot create cube transform"); }

    size_t inLen;
    unsigned char* in = read_all_stdin(&inLen);
    size_t bpp = 3 * sizeof(float);
    if (inLen % bpp != 0) die("stdin not a whole number of RGB float pixels");
    size_t nPix = inLen / bpp;

    unsigned char* out = calloc(nPix ? nPix : 1, bpp);
    if (!out) die("out of memory");

    cmsDoTransform(xf, in, out, (cmsUInt32Number)nPix);
    fwrite(out, 1, nPix * bpp, stdout);

    cmsDeleteTransform(xf);
    cmsCloseProfile(h);
    free(in);
    free(out);
    return 0;
}

/*
 *   t2dl-named <file>
 *       Loads a named-color profile from <file>, builds a
 *       TYPE_NAMED_COLOR_INDEX -> TYPE_RGB_16 transform to a built-in sRGB
 *       output, runs cmsTransform2DeviceLink (version 4.3), and writes the
 *       resulting named-color device-link profile's cmsSaveProfileToMem bytes
 *       to stdout. Exercises CreateNamedColorDevicelink; the test masks the
 *       header date/time.
 */
static int cmd_t2dl_named(int argc, char** argv)
{
    if (argc != 1) return 1;

    cmsHPROFILE hNamed = cmsOpenProfileFromFile(argv[0], "r");
    if (hNamed == NULL) die("cannot open named-color profile");

    cmsHPROFILE hOut = cmsCreate_sRGBProfile();
    if (hOut == NULL) { cmsCloseProfile(hNamed); die("cannot create sRGB"); }

    cmsHTRANSFORM xf = cmsCreateTransform(hNamed, TYPE_NAMED_COLOR_INDEX,
                                          hOut, TYPE_RGB_16, INTENT_PERCEPTUAL, 0);
    if (!xf) { cmsCloseProfile(hNamed); cmsCloseProfile(hOut); die("cannot create named transform"); }

    cmsHPROFILE dl = cmsTransform2DeviceLink(xf, 4.3, 0);
    if (!dl) { cmsDeleteTransform(xf); cmsCloseProfile(hNamed); cmsCloseProfile(hOut); die("cannot build devicelink"); }

    cmsUInt32Number needed = 0;
    if (!cmsSaveProfileToMem(dl, NULL, &needed)) die("cannot size profile");
    unsigned char* mem = malloc(needed ? needed : 1);
    if (!mem) die("out of memory");
    if (!cmsSaveProfileToMem(dl, mem, &needed)) { free(mem); die("cannot save profile"); }

    fwrite(mem, 1, needed, stdout);

    free(mem);
    cmsCloseProfile(dl);
    cmsDeleteTransform(xf);
    cmsCloseProfile(hNamed);
    cmsCloseProfile(hOut);
    return 0;
}

/*
 *   cgats-roundtrip [file]
 *       Reads an IT8/CGATS sheet from stdin (or from <file> if given),
 *       cmsIT8LoadFromMem, then cmsIT8SaveToMem, and writes the serialized
 *       text to stdout. The trailing NUL that cmsIT8SaveToMem appends is
 *       dropped so the output equals the SaveToFile text, giving byte-exact
 *       save targets for the Go writer.
 */
static int cmd_cgats_roundtrip(int argc, char** argv)
{
    size_t len;
    unsigned char* in;

    if (argc >= 1 && strcmp(argv[0], "-") != 0) {
        FILE* fp = fopen(argv[0], "rb");
        if (!fp) die("cannot open cgats file");
        size_t cap = 1 << 16, n;
        in = malloc(cap); len = 0;
        if (!in) die("out of memory");
        while ((n = fread(in + len, 1, cap - len, fp)) > 0) {
            len += n;
            if (len == cap) { cap *= 2; in = realloc(in, cap); if (!in) die("out of memory"); }
        }
        fclose(fp);
    } else {
        in = read_all_stdin(&len);
    }

    cmsHANDLE h = cmsIT8LoadFromMem(NULL, in, (cmsUInt32Number) len);
    if (h == NULL) { free(in); return 2; }

    cmsUInt32Number needed = 0;
    if (!cmsIT8SaveToMem(h, NULL, &needed)) { cmsIT8Free(h); free(in); die("cannot size cgats"); }

    char* mem = malloc(needed ? needed : 1);
    if (!mem) { cmsIT8Free(h); free(in); die("out of memory"); }
    if (!cmsIT8SaveToMem(h, mem, &needed)) { free(mem); cmsIT8Free(h); free(in); die("cannot save cgats"); }

    /* Drop the trailing NUL cmsIT8SaveToMem counts in needed. */
    if (needed > 0) needed--;
    fwrite(mem, 1, needed, stdout);

    free(mem);
    cmsIT8Free(h);
    free(in);
    return 0;
}

/*
 *   cgats-get <file|-> <table> <prop>
 *       Loads an IT8 sheet (from <file>, or stdin when "-"), selects <table>,
 *       and prints cmsIT8GetProperty(prop) followed by a newline. Nothing (an
 *       empty line) is printed when the property is absent.
 */
static int cmd_cgats_get(int argc, char** argv)
{
    if (argc < 3) return 1;

    size_t len;
    unsigned char* in;
    if (strcmp(argv[0], "-") == 0) {
        in = read_all_stdin(&len);
    } else {
        FILE* fp = fopen(argv[0], "rb");
        if (!fp) die("cannot open cgats file");
        size_t cap = 1 << 16, n;
        in = malloc(cap); len = 0;
        if (!in) die("out of memory");
        while ((n = fread(in + len, 1, cap - len, fp)) > 0) {
            len += n;
            if (len == cap) { cap *= 2; in = realloc(in, cap); if (!in) die("out of memory"); }
        }
        fclose(fp);
    }

    cmsHANDLE h = cmsIT8LoadFromMem(NULL, in, (cmsUInt32Number) len);
    if (h == NULL) { free(in); return 2; }

    cmsUInt32Number nTable = (cmsUInt32Number) strtoul(argv[1], NULL, 0);
    cmsIT8SetTable(h, nTable);

    const char* v = cmsIT8GetProperty(h, argv[2]);
    printf("%s\n", v ? v : "");

    cmsIT8Free(h);
    free(in);
    return 0;
}

/* Run a math function for each argument on stdin. */
static int cmd_math(int argc, char** argv)
{
    if (argc != 1) return 1;
    const int is_pow = strcmp(argv[0], "pow") == 0, is_exp = strcmp(argv[0], "exp") == 0;
    double x[2], result;

    while (fread(x, sizeof(double), 1 + is_pow, stdin) == (size_t)(1 + is_pow)) {
        result = is_pow ? pow(x[0], x[1]) : is_exp ? exp(x[0]) : log(x[0]);
        fwrite(&result, sizeof(double), 1, stdout);
    }
    return 0;
}

int main(int argc, char** argv)
{
    cmsSetLogErrorHandler(log_handler);

    if (argc < 2) {
        fprintf(stderr, "usage: oracle <command> [args...]\n");
        return 1;
    }
    const char* cmd = argv[1];
    int rc;

    if (strcmp(cmd, "version") == 0) {
        printf("%d\n", LCMS_VERSION);
        return 0;
    }
    else if (strcmp(cmd, "xform") == 0)        rc = cmd_xform(argc - 2, argv + 2);
    else if (strcmp(cmd, "curve-eval") == 0)   rc = cmd_curve_eval(argc - 2, argv + 2);
    else if (strcmp(cmd, "profile-info") == 0) rc = cmd_profile_info(argc - 2, argv + 2);
    else if (strcmp(cmd, "profile-id") == 0)   rc = cmd_profile_id(argc - 2, argv + 2);
    else if (strcmp(cmd, "save-mem") == 0)     rc = cmd_save_mem(argc - 2, argv + 2);
    else if (strcmp(cmd, "rewrite-tags") == 0) rc = cmd_rewrite_tags(argc - 2, argv + 2);
    else if (strcmp(cmd, "interp-eval") == 0)  rc = cmd_interp_eval(argc - 2, argv + 2);
    else if (strcmp(cmd, "blackpoint") == 0)   rc = cmd_blackpoint(argc - 2, argv + 2);
    else if (strcmp(cmd, "unpack") == 0)       rc = cmd_unpack(argc - 2, argv + 2);
    else if (strcmp(cmd, "pack") == 0)         rc = cmd_pack(argc - 2, argv + 2);
    else if (strcmp(cmd, "cam02") == 0)        rc = cmd_cam02(argc - 2, argv + 2);
    else if (strcmp(cmd, "detect-tac") == 0)   rc = cmd_detect_tac(argc - 2, argv + 2);
    else if (strcmp(cmd, "detect-rgb-gamma") == 0) rc = cmd_detect_rgb_gamma(argc - 2, argv + 2);
    else if (strcmp(cmd, "ps2") == 0)          rc = cmd_ps2(argc - 2, argv + 2);
    else if (strcmp(cmd, "cube") == 0)         rc = cmd_cube(argc - 2, argv + 2);
    else if (strcmp(cmd, "t2dl-named") == 0)   rc = cmd_t2dl_named(argc - 2, argv + 2);
    else if (strcmp(cmd, "cgats-roundtrip") == 0) rc = cmd_cgats_roundtrip(argc - 2, argv + 2);
    else if (strcmp(cmd, "cgats-get") == 0)    rc = cmd_cgats_get(argc - 2, argv + 2);
    else if (strcmp(cmd, "math") == 0)         rc = cmd_math(argc - 2, argv + 2);
    else {
        fprintf(stderr, "unknown command: %s\n", cmd);
        return 1;
    }

    if (rc == 1) fprintf(stderr, "bad arguments for %s\n", cmd);
    return rc;
}
