// jxlref gives the comparison tests access to libjxl.
//
// Usage:
//   jxlref decode IN.jxl OUT.raw THREADS [srgb]
//   jxlref encode IN.raw OUT.jxl THREADS DISTANCE [SETTING=VALUE]...
//   jxlref transcode IN.jpg OUT.jxl
//   jxlref reconstruct IN.jxl OUT.jpg
//
// A setting is a number from JxlEncoderFrameSettingId, such as 0 for the effort.
//
// A raw file starts with ten 32-bit integers: the width, the height, the number of color channels, 1 if there is an
// alpha channel, the bits per sample, the exponent bits, the ticks per second (numerator and denominator), the number
// of loops, and the number of bytes of the ICC profile (0 for sRGB). The profile is next. Then each frame has its
// duration in ticks, and its samples as 32-bit floating point numbers with all channels of a pixel together.

#include <stdint.h>
#include <stdio.h>
#include <stdlib.h>
#include <string.h>

#include <jxl/cms.h>
#include <jxl/decode.h>
#include <jxl/encode.h>
#include <jxl/thread_parallel_runner.h>

// CHECK stops the program with a message if a condition is false.
#define CHECK(condition)                                                          \
  do {                                                                            \
    if (!(condition)) {                                                           \
      fprintf(stderr, "%s:%d: %s is false\n", __FILE__, __LINE__, #condition);    \
      exit(1);                                                                    \
    }                                                                             \
  } while (0)

enum { WIDTH, HEIGHT, COLORS, ALPHA, BITS, EXPONENT, TPS_NUM, TPS_DEN, LOOPS, ICC_SIZE, HEADER_SIZE };

// read_file returns the contents of a file and sets *size to its length.
static uint8_t* read_file(const char* path, size_t* size) {
  FILE* f = fopen(path, "rb");
  CHECK(f != NULL);
  fseek(f, 0, SEEK_END);
  *size = ftell(f);
  rewind(f);
  uint8_t* data = malloc(*size + 1);
  CHECK(data != NULL && fread(data, 1, *size, f) == *size);
  fclose(f);
  return data;
}

// decode writes all frames of the JPEG XL file in as the raw file out. If srgb is 0, the samples are in the color space
// of the original image. If it is 1, libjxl converts XYB images to sRGB.
static void decode(const char* in, const char* out, int threads, int srgb) {
  size_t size, pixels_size = 0, icc_size = 0;
  uint8_t* data = read_file(in, &size);
  uint8_t* icc = NULL;
  float* pixels = NULL;
  JxlBasicInfo info;
  JxlFrameHeader frame;
  JxlPixelFormat format = {0, JXL_TYPE_FLOAT, JXL_NATIVE_ENDIAN, 0};
  JxlDecoder* dec = JxlDecoderCreate(NULL);
  void* runner = JxlThreadParallelRunnerCreate(NULL, threads);
  FILE* f = fopen(out, "wb");
  CHECK(f != NULL);
  CHECK(JxlDecoderSetParallelRunner(dec, JxlThreadParallelRunner, runner) == JXL_DEC_SUCCESS);
  CHECK(JxlDecoderSubscribeEvents(dec, JXL_DEC_BASIC_INFO | JXL_DEC_COLOR_ENCODING | JXL_DEC_FRAME |
                                           JXL_DEC_FULL_IMAGE) == JXL_DEC_SUCCESS);
  CHECK(JxlDecoderSetCms(dec, *JxlGetDefaultCms()) == JXL_DEC_SUCCESS);
  JxlDecoderSetInput(dec, data, size);
  JxlDecoderCloseInput(dec);
  for (;;) {
    JxlDecoderStatus status = JxlDecoderProcessInput(dec);
    if (status == JXL_DEC_SUCCESS) break;
    switch (status) {
      case JXL_DEC_BASIC_INFO:
        CHECK(JxlDecoderGetBasicInfo(dec, &info) == JXL_DEC_SUCCESS);
        format.num_channels = info.num_color_channels + (info.alpha_bits > 0);
        break;
      case JXL_DEC_COLOR_ENCODING: {
        JxlColorEncoding color;
        if (srgb) {
          JxlColorEncodingSetToSRGB(&color, info.num_color_channels == 1);
          JxlDecoderSetOutputColorProfile(dec, &color, NULL, 0);
        } else if (JxlDecoderGetColorAsEncodedProfile(dec, JXL_COLOR_PROFILE_TARGET_ORIGINAL, &color) == JXL_DEC_SUCCESS) {
          JxlDecoderSetOutputColorProfile(dec, &color, NULL, 0);
        } else {
          size_t n;
          CHECK(JxlDecoderGetICCProfileSize(dec, JXL_COLOR_PROFILE_TARGET_ORIGINAL, &n) == JXL_DEC_SUCCESS);
          uint8_t* original = malloc(n);
          CHECK(JxlDecoderGetColorAsICCProfile(dec, JXL_COLOR_PROFILE_TARGET_ORIGINAL, original, n) == JXL_DEC_SUCCESS);
          // This has no effect if the image is not in XYB, because its samples are already in this space.
          JxlDecoderSetOutputColorProfile(dec, NULL, original, n);
          free(original);
        }
        CHECK(JxlDecoderGetICCProfileSize(dec, JXL_COLOR_PROFILE_TARGET_DATA, &icc_size) == JXL_DEC_SUCCESS);
        icc = malloc(icc_size);
        CHECK(JxlDecoderGetColorAsICCProfile(dec, JXL_COLOR_PROFILE_TARGET_DATA, icc, icc_size) == JXL_DEC_SUCCESS);
        int32_t header[HEADER_SIZE] = {info.xsize, info.ysize, info.num_color_channels, info.alpha_bits > 0,
                                       info.bits_per_sample, info.exponent_bits_per_sample,
                                       info.have_animation ? info.animation.tps_numerator : 0,
                                       info.have_animation ? info.animation.tps_denominator : 0,
                                       info.have_animation ? info.animation.num_loops : 0, icc_size};
        fwrite(header, sizeof header, 1, f);
        fwrite(icc, 1, icc_size, f);
        break;
      }
      case JXL_DEC_FRAME:
        CHECK(JxlDecoderGetFrameHeader(dec, &frame) == JXL_DEC_SUCCESS);
        break;
      case JXL_DEC_NEED_IMAGE_OUT_BUFFER:
        CHECK(JxlDecoderImageOutBufferSize(dec, &format, &pixels_size) == JXL_DEC_SUCCESS);
        pixels = realloc(pixels, pixels_size);
        CHECK(JxlDecoderSetImageOutBuffer(dec, &format, pixels, pixels_size) == JXL_DEC_SUCCESS);
        break;
      case JXL_DEC_FULL_IMAGE:
        fwrite(&frame.duration, 4, 1, f);
        fwrite(pixels, 1, pixels_size, f);
        break;
      default:
        fprintf(stderr, "libjxl does not decode the file: status %d\n", status);
        exit(1);
    }
  }
  CHECK(fclose(f) == 0);
  JxlDecoderDestroy(dec);
  JxlThreadParallelRunnerDestroy(runner);
}

// write_output gets the compressed data from the encoder and writes it to a file.
static void write_output(JxlEncoder* enc, const char* path) {
  static uint8_t buffer[1 << 16];
  FILE* f = fopen(path, "wb");
  CHECK(f != NULL);
  JxlEncoderStatus status;
  do {
    uint8_t* next = buffer;
    size_t available = sizeof buffer;
    status = JxlEncoderProcessOutput(enc, &next, &available);
    CHECK(status != JXL_ENC_ERROR);
    fwrite(buffer, 1, next - buffer, f);
  } while (status == JXL_ENC_NEED_MORE_OUTPUT);
  CHECK(fclose(f) == 0);
}

// encode compresses the raw file in as the JPEG XL file out. A distance of 0 is lossless. The options have the form
// SETTING=VALUE.
static void encode(const char* in, const char* out, int threads, float distance, char** options, int count) {
  size_t size;
  uint8_t* data = read_file(in, &size);
  const int32_t* header = (const int32_t*)data;
  CHECK(size >= HEADER_SIZE * 4);
  JxlEncoder* enc = JxlEncoderCreate(NULL);
  void* runner = JxlThreadParallelRunnerCreate(NULL, threads);
  CHECK(JxlEncoderSetParallelRunner(enc, JxlThreadParallelRunner, runner) == JXL_ENC_SUCCESS);
  JxlEncoderSetCms(enc, *JxlGetDefaultCms());
  JxlBasicInfo info;
  JxlEncoderInitBasicInfo(&info);
  info.xsize = header[WIDTH];
  info.ysize = header[HEIGHT];
  info.num_color_channels = header[COLORS];
  info.bits_per_sample = header[BITS];
  info.exponent_bits_per_sample = header[EXPONENT];
  if (header[ALPHA]) {
    info.num_extra_channels = 1;
    info.alpha_bits = header[BITS];
    info.alpha_exponent_bits = header[EXPONENT];
  }
  if (header[TPS_NUM]) {
    info.have_animation = JXL_TRUE;
    info.animation.tps_numerator = header[TPS_NUM];
    info.animation.tps_denominator = header[TPS_DEN];
    info.animation.num_loops = header[LOOPS];
  }
  info.uses_original_profile = distance == 0;
  if (header[BITS] > 12) CHECK(JxlEncoderSetCodestreamLevel(enc, 10) == JXL_ENC_SUCCESS);
  CHECK(JxlEncoderSetBasicInfo(enc, &info) == JXL_ENC_SUCCESS);
  const uint8_t* next = data + HEADER_SIZE * 4;
  if (header[ICC_SIZE]) {
    CHECK(JxlEncoderSetICCProfile(enc, next, header[ICC_SIZE]) == JXL_ENC_SUCCESS);
    next += header[ICC_SIZE];
  } else {
    JxlColorEncoding color;
    JxlColorEncodingSetToSRGB(&color, header[COLORS] == 1);
    CHECK(JxlEncoderSetColorEncoding(enc, &color) == JXL_ENC_SUCCESS);
  }
  JxlPixelFormat format = {header[COLORS] + header[ALPHA], JXL_TYPE_FLOAT, JXL_NATIVE_ENDIAN, 0};
  size_t pixels_size = 4 * (size_t)header[WIDTH] * header[HEIGHT] * format.num_channels;
  while (next < data + size) {
    JxlEncoderFrameSettings* settings = JxlEncoderFrameSettingsCreate(enc, NULL);
    for (int i = 0; i < count; i++) {
      int setting, value;
      CHECK(sscanf(options[i], "%d=%d", &setting, &value) == 2);
      if (setting == JXL_ENC_FRAME_SETTING_PHOTON_NOISE) {
        CHECK(JxlEncoderFrameSettingsSetFloatOption(settings, setting, value) == JXL_ENC_SUCCESS);
      } else {
        CHECK(JxlEncoderFrameSettingsSetOption(settings, setting, value) == JXL_ENC_SUCCESS);
      }
    }
    if (distance == 0) {
      CHECK(JxlEncoderSetFrameLossless(settings, JXL_TRUE) == JXL_ENC_SUCCESS);
    } else {
      CHECK(JxlEncoderSetFrameDistance(settings, distance) == JXL_ENC_SUCCESS);
    }
    if (header[TPS_NUM]) {
      JxlFrameHeader frame;
      JxlEncoderInitFrameHeader(&frame);
      memcpy(&frame.duration, next, 4);
      CHECK(JxlEncoderSetFrameHeader(settings, &frame) == JXL_ENC_SUCCESS);
    }
    next += 4;
    CHECK(JxlEncoderAddImageFrame(settings, &format, next, pixels_size) == JXL_ENC_SUCCESS);
    next += pixels_size;
  }
  JxlEncoderCloseInput(enc);
  write_output(enc, out);
  JxlEncoderDestroy(enc);
  JxlThreadParallelRunnerDestroy(runner);
}

// transcode compresses the JPEG file in as the JPEG XL file out, with the data that restores the JPEG file.
static void transcode(const char* in, const char* out) {
  size_t size;
  uint8_t* data = read_file(in, &size);
  JxlEncoder* enc = JxlEncoderCreate(NULL);
  CHECK(JxlEncoderStoreJPEGMetadata(enc, JXL_TRUE) == JXL_ENC_SUCCESS);
  JxlEncoderFrameSettings* settings = JxlEncoderFrameSettingsCreate(enc, NULL);
  CHECK(JxlEncoderAddJPEGFrame(settings, data, size) == JXL_ENC_SUCCESS);
  JxlEncoderCloseInput(enc);
  write_output(enc, out);
  JxlEncoderDestroy(enc);
}

// reconstruct writes the JPEG file that the JPEG XL file in contains.
static void reconstruct(const char* in, const char* out) {
  size_t size, capacity = 1 << 26;
  uint8_t* data = read_file(in, &size);
  uint8_t* jpeg = malloc(capacity);
  JxlDecoder* dec = JxlDecoderCreate(NULL);
  CHECK(JxlDecoderSubscribeEvents(dec, JXL_DEC_JPEG_RECONSTRUCTION | JXL_DEC_FULL_IMAGE) == JXL_DEC_SUCCESS);
  JxlDecoderSetInput(dec, data, size);
  JxlDecoderCloseInput(dec);
  CHECK(JxlDecoderProcessInput(dec) == JXL_DEC_JPEG_RECONSTRUCTION);
  CHECK(JxlDecoderSetJPEGBuffer(dec, jpeg, capacity) == JXL_DEC_SUCCESS);
  CHECK(JxlDecoderProcessInput(dec) == JXL_DEC_FULL_IMAGE);
  FILE* f = fopen(out, "wb");
  CHECK(f != NULL);
  fwrite(jpeg, 1, capacity - JxlDecoderReleaseJPEGBuffer(dec), f);
  CHECK(fclose(f) == 0);
  JxlDecoderDestroy(dec);
}

int main(int argc, char** argv) {
  if ((argc == 5 || argc == 6) && !strcmp(argv[1], "decode")) {
    decode(argv[2], argv[3], atoi(argv[4]), argc == 6 && !strcmp(argv[5], "srgb"));
  } else if (argc >= 6 && !strcmp(argv[1], "encode")) {
    encode(argv[2], argv[3], atoi(argv[4]), atof(argv[5]), argv + 6, argc - 6);
  } else if (argc == 4 && !strcmp(argv[1], "transcode")) {
    transcode(argv[2], argv[3]);
  } else if (argc == 4 && !strcmp(argv[1], "reconstruct")) {
    reconstruct(argv[2], argv[3]);
  } else {
    fprintf(stderr, "The start of jxlref.c shows the arguments.\n");
    return 2;
  }
  return 0;
}
