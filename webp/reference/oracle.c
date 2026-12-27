/*
 * Runs functions of the C version of WebP, so that the tests can compare the
 * Go module with it.
 *
 * Usage: oracle COMMAND < REQUESTS > ANSWERS
 *
 * Each request and each answer is a block: its size as uint32 in the byte
 * order of the processor, and its data.
 *
 *   demux     The request is a file, which can be incomplete. The answer is a
 *             text with its structure.
 *   mux       The request is a file. The answer is the file that the mux
 *             library makes from it, or nothing after an error.
 *   animate   The request is a file. The answer has the timestamp as int32
 *             and the canvas of each frame.
 *   decode    The request has 12 numbers of the type int32, which are the
 *             fields of DecodeOptions and a flag for YUV, and a file. The
 *             answer has the pixels, or the planes Y, U, V and A.
 *   encode    The request has 7 numbers of the type int32, which are the
 *             width, the height and the fields of EncodeOptions, and RGBA
 *             pixels. The answer is the file.
 */
#include <stdint.h>
#include <stdio.h>
#include <stdlib.h>
#include <string.h>

#include "webp/decode.h"
#include "webp/demux.h"
#include "webp/encode.h"
#include "webp/mux.h"

/* The answer to the current request. */
typedef struct {
  uint8_t* data;
  size_t size, capacity;
} Buffer;

/* Stop the program with a message. */
static void die(const char* message) {
  fprintf(stderr, "oracle: %s\n", message);
  exit(1);
}

/* Append data to a buffer. */
static void append(Buffer* b, const void* data, size_t size) {
  if (b->size + size > b->capacity) {
    b->capacity = 2 * (b->size + size);
    b->data = realloc(b->data, b->capacity);
    if (b->data == NULL) die("out of memory");
  }
  if (size > 0) memcpy(b->data + b->size, data, size);
  b->size += size;
}

/* Calculate a checksum (FNV-1a), so that a text can show large data. */
static uint32_t checksum(const uint8_t* data, size_t size) {
  uint32_t h = 2166136261u;
  for (size_t i = 0; i < size; ++i) h = (h ^ data[i]) * 16777619u;
  return h;
}

/* Describe the structure of a file. */
static void demux(const WebPData* file, Buffer* out) {
  char line[256];
  WebPDemuxState state;
  WebPDemuxer* const d = WebPDemuxPartial(file, &state);
  WebPIterator f;
  WebPChunkIterator c;
  static const char* const names[] = {"ICCP", "EXIF", "XMP ", "ABCD"};

  append(out, line, snprintf(line, sizeof(line), "state %d\n", state));
  if (d == NULL) return;
  append(out, line, snprintf(line, sizeof(line), "flags %x size %dx%d loop %u background %x frames %u\n",
      WebPDemuxGetI(d, WEBP_FF_FORMAT_FLAGS), (int)WebPDemuxGetI(d, WEBP_FF_CANVAS_WIDTH),
      (int)WebPDemuxGetI(d, WEBP_FF_CANVAS_HEIGHT), WebPDemuxGetI(d, WEBP_FF_LOOP_COUNT),
      WebPDemuxGetI(d, WEBP_FF_BACKGROUND_COLOR), WebPDemuxGetI(d, WEBP_FF_FRAME_COUNT)));
  if (WebPDemuxGetFrame(d, 1, &f)) {
    do {
      if (f.fragment.size == 0) continue; /* The frame has no data yet. */
      append(out, line, snprintf(line, sizeof(line),
          "frame %d,%d %dx%d duration %d dispose %d blend %d alpha %d complete %d data %u %08x\n", f.x_offset, f.y_offset,
          f.width, f.height, f.duration, f.dispose_method, f.blend_method, f.has_alpha != 0, f.complete,
          (unsigned)f.fragment.size, checksum(f.fragment.bytes, f.fragment.size)));
    } while (WebPDemuxNextFrame(&f));
  }
  for (int i = 0; i < 4; ++i) {
    if (!WebPDemuxGetChunk(d, names[i], 1, &c)) continue;
    do {
      append(out, line, snprintf(line, sizeof(line), "chunk %s %u %08x\n", names[i], (unsigned)c.chunk.size,
          checksum(c.chunk.bytes, c.chunk.size)));
    } while (WebPDemuxNextChunk(&c));
  }
  WebPDemuxDelete(d);
}

/* Read a file with the mux library and write it again. */
static void mux(const WebPData* file, Buffer* out) {
  WebPData result;
  WebPMux* const m = WebPMuxCreate(file, 0);
  if (m == NULL) return;
  if (WebPMuxAssemble(m, &result) == WEBP_MUX_OK) append(out, result.bytes, result.size);
  WebPDataClear(&result);
  WebPMuxDelete(m);
}

/* Decode all frames of an animation. */
static void animate(const WebPData* file, Buffer* out) {
  WebPAnimInfo info;
  uint8_t* canvas;
  int timestamp;
  WebPAnimDecoder* const d = WebPAnimDecoderNew(file, NULL);
  if (d == NULL) return;
  WebPAnimDecoderGetInfo(d, &info);
  while (WebPAnimDecoderHasMoreFrames(d) && WebPAnimDecoderGetNext(d, &canvas, &timestamp)) {
    append(out, &timestamp, sizeof(timestamp));
    append(out, canvas, (size_t)4 * info.canvas_width * info.canvas_height);
  }
  WebPAnimDecoderDelete(d);
}

/* Decode one picture. */
static void decode(const WebPData* request, Buffer* out) {
  int32_t o[12];
  WebPDecoderConfig c;
  if (request->size < sizeof(o) || !WebPInitDecoderConfig(&c)) die("wrong request");
  memcpy(o, request->bytes, sizeof(o));
  c.options.use_cropping = o[2] > 0;
  c.options.crop_left = o[0];
  c.options.crop_top = o[1];
  c.options.crop_width = o[2];
  c.options.crop_height = o[3];
  c.options.use_scaling = o[4] > 0;
  c.options.scaled_width = o[4];
  c.options.scaled_height = o[5];
  c.options.bypass_filtering = o[6];
  c.options.no_fancy_upsampling = o[7];
  c.options.flip = o[8];
  c.options.dithering_strength = o[9];
  c.options.alpha_dithering_strength = o[10];
  c.output.colorspace = o[11] ? MODE_YUVA : MODE_RGBA;
  if (WebPDecode(request->bytes + sizeof(o), request->size - sizeof(o), &c) != VP8_STATUS_OK) return;
  if (o[11]) {
    const WebPYUVABuffer* const p = &c.output.u.YUVA;
    const int width = c.output.width, height = c.output.height;
    for (int y = 0; y < height; ++y) append(out, p->y + y * p->y_stride, width);
    for (int y = 0; y < (height + 1) / 2; ++y) append(out, p->u + y * p->u_stride, (width + 1) / 2);
    for (int y = 0; y < (height + 1) / 2; ++y) append(out, p->v + y * p->v_stride, (width + 1) / 2);
    for (int y = 0; y < height; ++y) append(out, p->a + y * p->a_stride, width);
  } else {
    for (int y = 0; y < c.output.height; ++y) {
      append(out, c.output.u.RGBA.rgba + y * c.output.u.RGBA.stride, 4 * c.output.width);
    }
  }
  WebPFreeDecBuffer(&c.output);
}

/* Compress one picture. */
static void encode(const WebPData* request, Buffer* out) {
  int32_t o[7];
  WebPConfig c;
  WebPPicture p;
  WebPMemoryWriter w;
  if (request->size < sizeof(o) || !WebPConfigInit(&c) || !WebPPictureInit(&p)) die("wrong request");
  memcpy(o, request->bytes, sizeof(o));
  if (request->size != sizeof(o) + (size_t)4 * o[0] * o[1]) die("wrong number of pixels");
  p.width = o[0];
  p.height = o[1];
  c.lossless = o[2];
  c.quality = o[3];
  c.method = o[4];
  c.near_lossless = o[5];
  c.exact = o[6];
  p.use_argb = c.lossless;
  p.writer = WebPMemoryWrite;
  p.custom_ptr = &w;
  WebPMemoryWriterInit(&w);
  if (!WebPPictureImportRGBA(&p, request->bytes + sizeof(o), 4 * p.width) || !WebPEncode(&c, &p)) {
    die("the picture cannot be compressed");
  }
  append(out, w.mem, w.size);
  WebPMemoryWriterClear(&w);
  WebPPictureFree(&p);
}

static const struct {
  const char* name;
  void (*run)(const WebPData* request, Buffer* out);
} commands[] = {{"demux", demux}, {"mux", mux}, {"animate", animate},
                {"decode", decode}, {"encode", encode}};

int main(int argc, char** argv) {
  void (*run)(const WebPData*, Buffer*) = NULL;
  Buffer out = {0};
  uint32_t size;

  for (size_t i = 0; argc == 2 && i < sizeof(commands) / sizeof(commands[0]); ++i) {
    if (strcmp(argv[1], commands[i].name) == 0) run = commands[i].run;
  }
  if (run == NULL) die("unknown command");
  while (fread(&size, sizeof(size), 1, stdin) == 1) {
    uint8_t* const data = malloc(size + 1);
    const WebPData request = {data, size};
    if (data == NULL || fread(data, 1, size, stdin) != size) die("incomplete request");
    out.size = 0;
    run(&request, &out);
    size = (uint32_t)out.size;
    fwrite(&size, sizeof(size), 1, stdout);
    fwrite(out.data, 1, out.size, stdout);
    free(data);
  }
  free(out.data);
  return 0;
}
