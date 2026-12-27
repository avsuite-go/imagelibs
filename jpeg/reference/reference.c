/*
 * Decode or encode one picture with the C library. The tests of the Go package compare their results with the output.
 *
 *   reference decode [option=value ...] < picture.jpg > samples
 *   reference encode width=W height=H [option=value ...] < samples > picture.jpg
 *
 * The output of "decode" starts with a line of numbers: width, height, components, number of colors in the palette, and
 * position after the picture. The palette and the samples follow. All samples are 16-bit little-endian words. "encode"
 * reads samples in the same format. The exit status is 1 if the library reports an error.
 */
#include <stdio.h>
#include <stdlib.h>
#include <string.h>
#include <setjmp.h>
#include "jpeglib.h"

static int argCount;
static char **args;
static jmp_buf failed;

/* Return the value of an option, or a default value. name is the name of the option. */
static const char *option(const char *name, const char *other) {
  size_t n = strlen(name);
  for (int i = 2; i < argCount; i++)
    if (!strncmp(args[i], name, n) && args[i][n] == '=') return args[i] + n + 1;
  return other;
}

/* Return the value of an option as a number. */
static int number(const char *name, int other) {
  const char *s = option(name, NULL);
  return s ? atoi(s) : other;
}

/* Leave the library after an error. */
static void onError(j_common_ptr info) {
  (*info->err->output_message)(info);
  longjmp(failed, 1);
}

/* Read all data from the standard input. size gets the number of bytes. */
static unsigned char *readAll(size_t *size) {
  size_t room = 1 << 16;
  unsigned char *data = malloc(room);
  *size = 0;
  for (size_t n; (n = fread(data + *size, 1, room - *size, stdin)) > 0;) {
    *size += n;
    if (*size == room) data = realloc(data, room *= 2);
  }
  return data;
}

/* Write samples as 16-bit words. bits selects the type of the samples. */
static void writeSamples(const void *samples, size_t count, int bits) {
  for (size_t i = 0; i < count; i++) {
    int v = bits <= 8 ? ((const JSAMPLE *)samples)[i] : ((const unsigned short *)samples)[i];
    putchar(v & 255);
    putchar(v >> 8);
  }
}

/* Decode a picture. */
static int decode(void) {
  struct jpeg_decompress_struct d;
  struct jpeg_error_mgr err;
  size_t size;
  unsigned char *data = readAll(&size);

  d.err = jpeg_std_error(&err);
  err.error_exit = onError;
  if (setjmp(failed)) return 1;
  jpeg_create_decompress(&d);
  jpeg_mem_src(&d, data, size);
  jpeg_read_header(&d, TRUE);
  d.jpeg_color_space = number("source", d.jpeg_color_space);
  d.out_color_space = number("out", d.out_color_space);
  d.scale_num = number("num", 1);
  d.scale_denom = number("denom", 1);
  d.dct_method = number("dct", JDCT_ISLOW);
  d.do_fancy_upsampling = number("fancy", 1);
  d.do_block_smoothing = number("smooth", 1);
  if (number("colors", 0)) {
    d.quantize_colors = TRUE;
    d.desired_number_of_colors = number("colors", 256);
    d.dither_mode = number("dither", JDITHER_FS);
    d.two_pass_quantize = !number("onepass", 0);
  }
  jpeg_start_decompress(&d);
  int bits = d.data_precision, colors = d.quantize_colors ? d.actual_number_of_colors : 0;
  size_t row = (size_t)d.output_width * d.output_components, total = 0;
  void *lines = calloc(row * d.output_height + 1, 2);
  while (d.output_scanline < d.output_height) {
    if (bits <= 8) {
      JSAMPROW p = (JSAMPROW)lines + total;
      total += row * jpeg_read_scanlines(&d, &p, 1);
    } else if (bits <= 12) {
      J12SAMPROW p = (J12SAMPROW)lines + total;
      total += row * jpeg12_read_scanlines(&d, &p, 1);
    } else {
      J16SAMPROW p = (J16SAMPROW)lines + total;
      total += row * jpeg16_read_scanlines(&d, &p, 1);
    }
  }
  int width = d.output_width, height = d.output_height, comps = d.output_components;
  unsigned short *palette = calloc(4 * 4096, 2);
  for (int i = 0; i < d.out_color_components && colors; i++)
    for (int c = 0; c < colors; c++)
      palette[i * colors + c] = bits <= 8 ? d.colormap[i][c] : ((J12SAMPARRAY)d.colormap)[i][c];
  int paletteSize = colors * d.out_color_components;
  /* An error after the last row is also an error of the picture. */
  jpeg_finish_decompress(&d);
  printf("%d %d %d %d %ld\n", width, height, comps, colors, (long)(size - d.src->bytes_in_buffer));
  writeSamples(palette, paletteSize, 16);
  writeSamples(lines, total, bits);
  return 0;
}

/* Encode a picture. */
static int encode(void) {
  struct jpeg_compress_struct c;
  struct jpeg_error_mgr err;
  size_t size;
  unsigned char *data = readAll(&size);

  c.err = jpeg_std_error(&err);
  err.error_exit = onError;
  if (setjmp(failed)) return 1;
  jpeg_create_compress(&c);
  jpeg_stdio_dest(&c, stdout);
  c.image_width = number("width", 0);
  c.image_height = number("height", 0);
  c.in_color_space = number("in", JCS_RGB);
  c.input_components = number("comps", 3);
  c.data_precision = number("bits", 8);
  jpeg_set_defaults(&c);
  if (option("jpeg", NULL)) jpeg_set_colorspace(&c, number("jpeg", 0));
  if (option("quality", NULL)) jpeg_set_quality(&c, number("quality", 75), number("baseline", 1));
  if (option("tables", NULL)) {
    const char *s = option("tables", "");
    for (int i = 0; i < c.num_components && s[i]; i++) c.comp_info[i].quant_tbl_no = s[i] - '0';
  }
  if (option("samp", NULL)) {
    const char *s = option("samp", "");
    for (int i = 0; i < c.num_components && s[0]; i++, s += 2) {
      c.comp_info[i].h_samp_factor = s[0] - '0';
      c.comp_info[i].v_samp_factor = s[1] - '0';
    }
  }
  c.dct_method = number("dct", JDCT_ISLOW);
  c.optimize_coding = number("optimize", c.optimize_coding);
  c.arith_code = number("arith", 0);
  c.restart_interval = number("restart", 0);
  c.restart_in_rows = number("rows", 0);
  c.smoothing_factor = number("smoothing", 0);
  if (option("predictor", NULL)) jpeg_enable_lossless(&c, number("predictor", 1), number("point", 0));
  if (number("progressive", 0)) jpeg_simple_progression(&c);
  jpeg_start_compress(&c, TRUE);
  if (option("comment", NULL))
    jpeg_write_marker(&c, JPEG_COM, (const JOCTET *)option("comment", ""), strlen(option("comment", "")));
  size_t row = (size_t)c.image_width * c.input_components;
  JSAMPLE *row8 = malloc(row + 1);
  unsigned short *row16 = malloc(2 * row + 1);
  for (size_t y = 0; y < c.image_height; y++) {
    for (size_t x = 0; x < row; x++) {
      size_t pos = 2 * (y * row + x);
      row16[x] = pos + 1 < size ? data[pos] | data[pos + 1] << 8 : 0;
      row8[x] = row16[x];
    }
    if (c.data_precision <= 8) {
      jpeg_write_scanlines(&c, &row8, 1);
    } else if (c.data_precision <= 12) {
      J12SAMPROW p = (J12SAMPROW)row16;
      jpeg12_write_scanlines(&c, &p, 1);
    } else {
      jpeg16_write_scanlines(&c, &row16, 1);
    }
  }
  jpeg_finish_compress(&c);
  return 0;
}

int main(int argc, char **argv) {
  argCount = argc;
  args = argv;
  if (argc > 1 && !strcmp(argv[1], "decode")) return decode();
  if (argc > 1 && !strcmp(argv[1], "encode")) return encode();
  return 2;
}
