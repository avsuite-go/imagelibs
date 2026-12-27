/*
 * Run many color transforms and write the resulting pixels.
 *
 * Usage: sweep < TRANSFORMS
 *
 * Each line of the input has six fields: the input profile, the output profile, their pixel formats, the intent and
 * the flags. A profile is the path of a file, or srgb, lab2, lab4 or xyz. The Go test TestSweep writes this input and
 * makes the same pixels.
 *
 * The output has one block of PIXELS * MAX_PIXEL_SIZE bytes for each transform. If the library refuses a transform,
 * all bytes of the block are 0xFF.
 */
#include "lcms2.h"

#include <stdio.h>
#include <string.h>

#define PIXELS 2000
#define MAX_PIXEL_SIZE 32

static unsigned char in[PIXELS * MAX_PIXEL_SIZE], out[PIXELS * MAX_PIXEL_SIZE];
static unsigned int seed;

/* Return the next 16-bit pseudorandom number. */
static unsigned int next(void)
{
    seed = seed * 1103515245u + 12345u;
    return seed >> 16;
}

/* Ignore the messages of the library, because the sweep contains transforms that it refuses. */
static void ignore(cmsContext context, cmsUInt32Number code, const char* text)
{
    (void)context;
    (void)code;
    (void)text;
}

/* Open a profile. The parameter name is a path or the name of a built-in profile. */
static cmsHPROFILE open_profile(const char* name)
{
    if (!strcmp(name, "srgb")) return cmsCreate_sRGBProfile();
    if (!strcmp(name, "lab2")) return cmsCreateLab2Profile(NULL);
    if (!strcmp(name, "lab4")) return cmsCreateLab4Profile(NULL);
    if (!strcmp(name, "xyz")) return cmsCreateXYZProfile();
    return cmsOpenProfileFromFile(name, "r");
}

/* Fill the input with pseudorandom pixels. The parameter format is the pixel format. */
static void make_pixels(cmsUInt32Number format)
{
    seed = 12345;
    if (!T_FLOAT(format)) {
        for (size_t i = 0; i < sizeof in; i++) in[i] = (unsigned char)next();
        return;
    }
    float scale = T_COLORSPACE(format) == PT_CMYK || T_COLORSPACE(format) == PT_Lab ? 100.0f : 1.0f;
    size_t count = PIXELS * (T_CHANNELS(format) + T_EXTRA(format));
    for (size_t i = 0; i < count; i++) {
        float value = (float)(next() & 0x3fff) / 16383.0f * scale;
        memcpy(in + 4 * i, &value, 4);
    }
}

int main(void)
{
    char from[1024], to[1024];
    unsigned int in_format, out_format, intent, flags;

    cmsSetLogErrorHandler(ignore);
    while (scanf("%1023s %1023s %u %u %u %u", from, to, &in_format, &out_format, &intent, &flags) == 6) {
        cmsHPROFILE source = open_profile(from), target = open_profile(to);
        cmsHTRANSFORM transform = NULL;
        if (source && target) transform = cmsCreateTransform(source, in_format, target, out_format, intent, flags);
        memset(out, transform ? 0 : 0xff, sizeof out);
        if (transform) {
            make_pixels(in_format);
            cmsDoTransform(transform, in, out, PIXELS);
            cmsDeleteTransform(transform);
        }
        if (source) cmsCloseProfile(source);
        if (target) cmsCloseProfile(target);
        fwrite(out, 1, sizeof out, stdout);
    }
    return 0;
}
