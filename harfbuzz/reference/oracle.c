// Oracle for the tests of the package harfbuzz: it shapes text with the C library.
//
// The program reads one request for each line and writes one answer for each request. An answer starts with a line that
// has the number of lines that follow. All numbers are decimal.
//
//   font PATH INDEX XSCALE YSCALE XPPEM YPPEM PTEM KERNING
//       Opens a font. All next requests use it. If KERNING is 1, the metrics of the font have synthetic kerning.
//       The answer has the number of glyphs and font units, then the characters ("c CHAR GLYPH"), the variations
//       ("v CHAR SELECTOR GLYPH") and the metrics ("g HADVANCE VADVANCE XORIGIN YORIGIN OK X Y WIDTH HEIGHT").
//   table TAG
//       Gives the contents of a table in hexadecimal.
//   point GLYPH INDEX
//       Gives the position of a point of an outline.
//   shape DIRECTION SCRIPT LANGUAGE FLAGS CLUSTERLEVEL INVISIBLE FEATURES BEFORE TEXT AFTER
//       Shapes a text. The lists use commas. A dash is an empty value. The answer has one line for each glyph:
//       "GLYPH CLUSTER XADVANCE YADVANCE XOFFSET YOFFSET FLAGS".

#include <hb.h>
#include <hb-ot.h>
#include <stdio.h>
#include <stdlib.h>
#include <string.h>

static char line[1 << 20];
static hb_font_t *font;
static hb_face_t *face;

// Give synthetic kerning for a pair of glyphs. The Go test has the same formula.
//
// Parameters: refer to hb_font_get_glyph_kerning_func_t.
static hb_position_t kerning(hb_font_t *f, void *data, hb_codepoint_t first, hb_codepoint_t second, void *user) {
    return (hb_position_t)((first * 7 + second * 13) % 64) - 32;
}

// Open a font and write its characters and metrics.
//
// Parameters:
//   path, index: the file and the number of the font in it.
//   xscale, yscale, xppem, yppem, ptem: the size.
//   kern: not zero for synthetic kerning.
static void open_font(const char *path, unsigned index, int xscale, int yscale, unsigned xppem, unsigned yppem,
                      float ptem, int kern) {
    hb_font_destroy(font);
    hb_face_destroy(face);
    hb_blob_t *blob = hb_blob_create_from_file(path);
    face = hb_face_create(blob, index);
    hb_blob_destroy(blob);
    hb_font_t *base = hb_font_create(face);
    hb_ot_font_set_funcs(base);
    unsigned upem = hb_face_get_upem(face), glyphs = hb_face_get_glyph_count(face);
    hb_font_set_scale(base, xscale ? xscale : (int)upem, yscale ? yscale : (int)upem);
    hb_font_set_ppem(base, xppem, yppem);
    hb_font_set_ptem(base, ptem);
    font = hb_font_create_sub_font(base);
    hb_font_destroy(base);
    hb_font_funcs_t *funcs = hb_font_funcs_create();
    if (kern) hb_font_funcs_set_glyph_h_kerning_func(funcs, kerning, NULL, NULL);
    hb_font_set_funcs(font, funcs, NULL, NULL);
    hb_font_funcs_destroy(funcs);

    hb_set_t *chars = hb_set_create(), *selectors = hb_set_create(), *varied = hb_set_create();
    // hb_face_collect_unicodes ignores some characters.
    for (hb_codepoint_t c = 0, g; c < 0x110000; c++)
        if (hb_font_get_nominal_glyph(font, c, &g)) hb_set_add(chars, c);
    hb_face_collect_variation_selectors(face, selectors);
    unsigned variations = 0;
    hb_codepoint_t c, s, g;
    for (s = HB_SET_VALUE_INVALID; hb_set_next(selectors, &s);) {
        hb_set_clear(varied);
        hb_face_collect_variation_unicodes(face, s, varied);
        variations += hb_set_get_population(varied);
    }
    printf("%u\n%u %u\n", 1 + hb_set_get_population(chars) + variations + glyphs, glyphs, upem);
    for (c = HB_SET_VALUE_INVALID; hb_set_next(chars, &c);) {
        g = 0;
        hb_font_get_nominal_glyph(font, c, &g);
        printf("c %u %u\n", c, g);
    }
    for (s = HB_SET_VALUE_INVALID; hb_set_next(selectors, &s);) {
        hb_set_clear(varied);
        hb_face_collect_variation_unicodes(face, s, varied);
        for (c = HB_SET_VALUE_INVALID; hb_set_next(varied, &c);) {
            g = 0;
            hb_font_get_variation_glyph(font, c, s, &g);
            printf("v %u %u %u\n", c, s, g);
        }
    }
    for (g = 0; g < glyphs; g++) {
        hb_position_t x = 0, y = 0;
        hb_glyph_extents_t e = {0};
        hb_font_get_glyph_origin_for_direction(font, g, HB_DIRECTION_TTB, &x, &y);
        int ok = hb_font_get_glyph_extents(font, g, &e);
        printf("g %d %d %d %d %d %d %d %d %d\n", hb_font_get_glyph_h_advance(font, g),
               hb_font_get_glyph_v_advance(font, g), x, y, ok, e.x_bearing, e.y_bearing, e.width, e.height);
    }
    hb_set_destroy(chars);
    hb_set_destroy(selectors);
    hb_set_destroy(varied);
}

// Add a list of characters to a buffer, or install it as context.
//
// Parameters:
//   buffer: the buffer.
//   list: numbers with commas between them, or "-".
//   where: -1 for the text before, 0 for the text, 1 for the text after.
static void add(hb_buffer_t *buffer, char *list, int where) {
    static hb_codepoint_t text[1 << 16];
    int n = 0;
    if (strcmp(list, "-"))
        for (char *p = strtok(list, ","); p && n < (int)(sizeof text / sizeof *text); p = strtok(NULL, ","))
            text[n++] = strtoul(p, NULL, 10);
    hb_buffer_add_codepoints(buffer, text, n, where < 0 ? n : 0, where ? 0 : n);
}

// Shape a text and write the glyphs.
//
// Parameters: the fields of the request.
static void shape(char *direction, char *script, char *language, unsigned flags, unsigned level, unsigned invisible,
                  char *features, char *before, char *text, char *after) {
    hb_buffer_t *buffer = hb_buffer_create();
    hb_buffer_set_cluster_level(buffer, level);
    if (strcmp(before, "-")) add(buffer, before, -1);
    add(buffer, text, 0);
    if (strcmp(after, "-")) add(buffer, after, 1);
    hb_buffer_set_flags(buffer, flags);
    if (strcmp(direction, "-")) hb_buffer_set_direction(buffer, hb_direction_from_string(direction, -1));
    if (strcmp(script, "-")) hb_buffer_set_script(buffer, hb_script_from_string(script, -1));
    hb_buffer_set_language(buffer, hb_language_from_string(strcmp(language, "-") ? language : "en", -1));
    if (invisible) hb_buffer_set_invisible_glyph(buffer, invisible);
    hb_buffer_guess_segment_properties(buffer);

    hb_feature_t list[64];
    unsigned count = 0;
    if (strcmp(features, "-"))
        for (char *p = strtok(features, ","); p && count < 64; p = strtok(NULL, ","))
            if (hb_feature_from_string(p, -1, &list[count])) count++;
    hb_shape(font, buffer, list, count);

    unsigned n;
    hb_glyph_info_t *info = hb_buffer_get_glyph_infos(buffer, &n);
    hb_glyph_position_t *pos = hb_buffer_get_glyph_positions(buffer, &n);
    printf("%u\n", n);
    for (unsigned i = 0; i < n; i++)
        printf("%u %u %d %d %d %d %u\n", info[i].codepoint, info[i].cluster, pos[i].x_advance, pos[i].y_advance,
               pos[i].x_offset, pos[i].y_offset, hb_glyph_info_get_glyph_flags(&info[i]));
    hb_buffer_destroy(buffer);
}

// Read the requests and answer them.
int main(void) {
    static char field[10][1 << 19];
    while (fgets(line, sizeof line, stdin)) {
        int index, xs, ys, xp, yp, kern;
        float ptem;
        unsigned a, b, c;
        if (sscanf(line, "font %[^\t]\t%d %d %d %d %d %f %d", field[0], &index, &xs, &ys, &xp, &yp, &ptem, &kern) == 8) {
            open_font(field[0], index, xs, ys, xp, yp, ptem, kern);
        } else if (!strncmp(line, "table ", 6)) {
            hb_blob_t *blob = hb_face_reference_table(face, hb_tag_from_string(line + 6, 4));
            unsigned n;
            const unsigned char *data = (const unsigned char *)hb_blob_get_data(blob, &n);
            puts("1");
            for (unsigned i = 0; i < n; i++) printf("%02x", data[i]);
            puts("");
            hb_blob_destroy(blob);
        } else if (sscanf(line, "point %u %u", &a, &b) == 2) {
            hb_position_t x = 0, y = 0;
            int ok = hb_font_get_glyph_contour_point(font, a, b, &x, &y);
            printf("1\n%d %d %d\n", ok, x, y);
        } else if (sscanf(line, "shape %s %s %s %u %u %u %s %s %s %s", field[0], field[1], field[2], &a, &b, &c,
                          field[3], field[4], field[5], field[6]) == 10) {
            shape(field[0], field[1], field[2], a, b, c, field[3], field[4], field[5], field[6]);
        } else {
            return 1;
        }
        fflush(stdout);
    }
    return 0;
}
