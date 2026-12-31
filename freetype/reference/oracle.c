/* Use of this source code is governed by the FreeType Project License in the LICENSE file.
 *
 * This program shows what the C library FreeType does. The tests start it and compare its answers with the module.
 *
 * It reads requests from the standard input: a line "COMMAND LENGTH SETTINGS", and then LENGTH bytes of data. It writes
 * a line "STATUS LENGTH" and then the answer, which is text. STATUS is 1 if there was no error.
 *
 *   open    data: a font. settings: the number of the font in the file. The answer has the properties of the font.
 *   attach  data: a file with metrics for the open font. The answer has the new properties of the font.
 *   size    settings: WIDTH HEIGHT XRESOLUTION YRESOLUTION. The answer has the properties of the size.
 *   line    settings: HEIGHT. The same as size, but HEIGHT is the distance from the descender to the ascender.
 *   tables  The answer has the entries of the tables "name" and "OS/2", and glyphs for characters with a selector.
 *   shapes  settings: FLAGS FIRST LAST STEP STRENGTH. The answer has the advance and checksums of thicker outlines.
 *   matrix  settings: XX XY YX YY DX DY. It sets the transformation of the font.
 *   kerning settings: FIRST LAST STEP. The answer has the kerning of pairs of glyphs.
 *   glyphs  settings: FLAGS FIRST LAST STEP FULL. The answer has one line for each glyph. If FULL is 0, the line has
 *           checksums for the outline and the picture. If not, it has all points and pixels.
 */
#include <stdarg.h>
#include <stdint.h>
#include <stdio.h>
#include <stdlib.h>
#include <string.h>

#include <ft2build.h>
#include FT_FREETYPE_H
#include FT_FONT_FORMATS_H
#include FT_BBOX_H
#include FT_ADVANCES_H
#include FT_GLYPH_H
#include FT_OUTLINE_H
#include FT_SFNT_NAMES_H
#include FT_STROKER_H
#include FT_TRUETYPE_TABLES_H
#include FT_TYPE1_TABLES_H

static FT_Library library;
static FT_Face face;
static char *text;
static size_t length, capacity;

/* Add formatted text to the answer.
 *
 * Parameters:
 *   format, ...: the same as for printf.
 */
static void add(const char *format, ...) {
    va_list args;
    if (capacity - length < 4096) {
        capacity = 2 * capacity + 8192;
        text = realloc(text, capacity);
    }
    va_start(args, format);
    length += (size_t)vsnprintf(text + length, 4096, format, args);
    va_end(args);
}

/* Add bytes to a checksum.
 *
 * Parameters:
 *   sum: the checksum. The first value is 14695981039346656037.
 *   data, size: the bytes.
 */
static uint64_t checksum(uint64_t sum, const void *data, size_t size) {
    const unsigned char *p = data;
    for (size_t i = 0; i < size; i++)
        sum = (sum ^ p[i]) * 1099511628211u;
    return sum;
}

#define CHECKSUM_START 14695981039346656037u

/* Describe the character maps of the font. */
static void describe_charmaps(void) {
    FT_CharMap active = face->charmap;
    for (int i = 0; i < face->num_charmaps; i++) {
        FT_CharMap map = face->charmaps[i];
        uint64_t sum = CHECKSUM_START;
        FT_UInt glyph;
        int count = 0;
        /* A map of format 14 does not contain characters. It selects the variants of characters in a different map. */
        if (FT_Set_Charmap(face, map))
            continue;
        for (FT_ULong code = FT_Get_First_Char(face, &glyph); glyph; code = FT_Get_Next_Char(face, code, &glyph)) {
            uint32_t pair[2] = {(uint32_t)code, glyph};
            sum = checksum(sum, pair, sizeof pair);
            count++;
        }
        for (FT_ULong code = 0; code < 0x11000; code++) {
            uint32_t index = FT_Get_Char_Index(face, code);
            sum = checksum(sum, &index, sizeof index);
        }
        add("charmap %d %d %08lx active=%d count=%d sum=%016llx\n", map->platform_id, map->encoding_id,
            (unsigned long)map->encoding, map == active, count, (unsigned long long)sum);
    }
    face->charmap = active;
}

/* Describe the font. */
static void describe_font(void) {
    uint64_t sum = CHECKSUM_START;
    int scalable = FT_IS_SCALABLE(face) != 0;
    add("format %s\nfamily %s\nstyle %s\n", FT_Get_Font_Format(face), face->family_name ? face->family_name : "",
        face->style_name ? face->style_name : "");
    add("faces %ld glyphs %ld flags %ld bold %d italic %d\n", face->num_faces, face->num_glyphs,
        face->face_flags & (FT_FACE_FLAG_SCALABLE | FT_FACE_FLAG_FIXED_WIDTH | FT_FACE_FLAG_SFNT |
                            FT_FACE_FLAG_VERTICAL | FT_FACE_FLAG_KERNING | FT_FACE_FLAG_TRICKY),
        (face->style_flags & FT_STYLE_FLAG_BOLD) != 0, (face->style_flags & FT_STYLE_FLAG_ITALIC) != 0);
    if (scalable)
        add("em %d box %ld %ld %ld %ld line %d %d %d advance %d underline %d %d\n", face->units_per_EM, face->bbox.xMin,
            face->bbox.yMin, face->bbox.xMax, face->bbox.yMax, face->ascender, face->descender, face->height,
            face->max_advance_width, face->underline_position, face->underline_thickness);
    describe_charmaps();
    for (FT_UInt i = 0; FT_HAS_GLYPH_NAMES(face) && i < (FT_UInt)face->num_glyphs; i++) {
        char name[128] = "";
        FT_Get_Glyph_Name(face, i, name, sizeof name);
        sum = checksum(sum, name, strlen(name) + 1);
    }
    add("names %d %016llx\n", FT_HAS_GLYPH_NAMES(face) != 0, (unsigned long long)sum);
}

/* Describe the outline of a glyph.
 *
 * Parameters:
 *   o: the outline.
 *   full: write all points.
 */
static void describe_outline(const FT_Outline *o, int full) {
    uint64_t sum = CHECKSUM_START;
    FT_BBox box = {0, 0, 0, 0};
    for (int i = 0; i < o->n_points; i++) {
        int32_t point[3] = {(int32_t)o->points[i].x, (int32_t)o->points[i].y, o->tags[i] & 3};
        sum = checksum(sum, point, sizeof point);
        if (full)
            add(" (%d,%d,%d)", point[0], point[1], point[2]);
    }
    for (int i = 0; i < o->n_contours; i++) {
        int32_t end = o->contours[i];
        sum = checksum(sum, &end, sizeof end);
        if (full)
            add(" end=%d", end);
    }
    FT_Outline_Get_BBox((FT_Outline *)o, &box);
    add(" outline=%d,%d,%d,%016llx box=%ld,%ld,%ld,%ld", o->n_points, o->n_contours,
        o->flags & (FT_OUTLINE_EVEN_ODD_FILL | FT_OUTLINE_REVERSE_FILL | FT_OUTLINE_OVERLAP), (unsigned long long)sum,
        box.xMin, box.yMin, box.xMax, box.yMax);
}

/* Return the gray level of a pixel.
 *
 * Parameters:
 *   b: the picture.
 *   x, y: the position.
 */
static unsigned char pixel(const FT_Bitmap *b, unsigned x, unsigned y) {
    const unsigned char *row = b->buffer + (ptrdiff_t)y * b->pitch;
    switch (b->pixel_mode) {
    case FT_PIXEL_MODE_MONO:
        return row[x / 8] >> (7 - x % 8) & 1;
    case FT_PIXEL_MODE_GRAY2:
        return row[x / 4] >> (6 - 2 * (x % 4)) & 3;
    case FT_PIXEL_MODE_GRAY4:
        return row[x / 2] >> (4 - 4 * (x % 2)) & 15;
    default:
        return row[x];
    }
}

/* Describe the picture of a glyph.
 *
 * Parameters:
 *   full: write all pixels.
 */
static void describe_bitmap(int full) {
    const FT_Bitmap *b = &face->glyph->bitmap;
    uint64_t sum = CHECKSUM_START;
    for (unsigned y = 0; y < b->rows; y++) {
        if (full)
            add(" ");
        for (unsigned x = 0; x < b->width; x++) {
            unsigned char level = pixel(b, x, y);
            sum = checksum(sum, &level, 1);
            if (full)
                add("%02x", level);
        }
    }
    add(" bitmap=%d,%d,%u,%u,%016llx", face->glyph->bitmap_left, face->glyph->bitmap_top, b->width, b->rows,
        (unsigned long long)sum);
}

/* Load and describe one glyph.
 *
 * Parameters:
 *   glyph: the index.
 *   flags: the flags for FT_Load_Glyph.
 *   full: write all points and pixels.
 */
static void describe_glyph(FT_UInt glyph, int flags, int full) {
    FT_GlyphSlot slot = face->glyph;
    const FT_Glyph_Metrics *m = &slot->metrics;
    add("%u", glyph);
    if (FT_Load_Glyph(face, glyph, flags)) {
        add(" error\n");
        return;
    }
    add(" size=%ld,%ld bearing=%ld,%ld advance=%ld,%ld,%ld vertical=%ld,%ld,%ld linear=%ld,%ld delta=%ld,%ld", m->width,
        m->height, m->horiBearingX, m->horiBearingY, m->horiAdvance, slot->advance.x, slot->advance.y, m->vertBearingX,
        m->vertBearingY, m->vertAdvance, slot->linearHoriAdvance, slot->linearVertAdvance, slot->lsb_delta,
        slot->rsb_delta);
    if (slot->format == FT_GLYPH_FORMAT_OUTLINE)
        describe_outline(&slot->outline, full);
    if (flags & FT_LOAD_NO_SCALE)
        add("\n");
    else if (FT_Render_Glyph(slot, FT_RENDER_MODE_NORMAL))
        add(" too large\n");
    else {
        describe_bitmap(full);
        add("\n");
    }
}

/* Describe the tables with names and general properties. */
static void describe_tables(void) {
    const char *name;
    PS_FontInfoRec info;
    TT_OS2 *os2 = FT_Get_Sfnt_Table(face, FT_SFNT_OS2);
    FT_UInt count = FT_Get_Sfnt_Name_Count(face);
    uint64_t sum = CHECKSUM_START;
    if (os2)
        add("os2 %d %d %d %d %d %d %d %d %d\n", os2->usWeightClass, os2->fsSelection, os2->yStrikeoutSize,
            os2->yStrikeoutPosition, os2->sTypoAscender, os2->sTypoDescender, os2->sTypoLineGap,
            (FT_Short)os2->usWinAscent, (FT_Short)os2->usWinDescent);
    for (FT_UInt i = 0; i < count; i++) {
        FT_SfntName n;
        if (!FT_Get_Sfnt_Name(face, i, &n))
            add("name %d %d %d %d %u %016llx\n", n.platform_id, n.encoding_id, n.language_id, n.name_id, n.string_len,
                (unsigned long long)checksum(CHECKSUM_START, n.string, n.string_len));
    }
    /* This function deletes a name that has a wrong character. */
    name = FT_Get_Postscript_Name(face);
    add("postscript %s %d\n", name ? name : "", !FT_Get_PS_Font_Info(face, &info));
    for (FT_ULong code = 0; code < 0x3000; code++)
        for (FT_ULong selector = 0xFE00; selector < 0xFE10; selector += 5) {
            uint32_t glyph = FT_Face_GetCharVariantIndex(face, code, selector);
            sum = checksum(sum, &glyph, sizeof glyph);
        }
    add("variants %016llx\n", (unsigned long long)sum);
}

/* Describe thicker outlines of a glyph.
 *
 * Parameters:
 *   glyph: the index.
 *   flags: the flags for FT_Load_Glyph.
 *   strength: the strength of the change.
 */
static void describe_shapes(FT_UInt glyph, int flags, FT_Pos strength) {
    FT_Fixed advance = 0;
    FT_Stroker stroker;
    add("%u", glyph);
    if (!FT_Get_Advance(face, glyph, FT_LOAD_NO_HINTING, &advance))
        add(" advance=%ld", advance);
    if (FT_Load_Glyph(face, glyph, flags) || face->glyph->format != FT_GLYPH_FORMAT_OUTLINE) {
        add(" no outline\n");
        return;
    }
    FT_Stroker_New(library, &stroker);
    FT_Stroker_Set(stroker, strength, FT_STROKER_LINECAP_ROUND, FT_STROKER_LINEJOIN_ROUND, 0);
    for (int inside = 0; inside < 2; inside++) {
        FT_Glyph g;
        FT_Get_Glyph(face->glyph, &g);
        if (FT_Glyph_StrokeBorder(&g, stroker, inside, 1))
            add(" error");
        else
            describe_outline(&((FT_OutlineGlyph)g)->outline, 0);
        FT_Done_Glyph(g);
    }
    FT_Stroker_Done(stroker);
    if (FT_Outline_Embolden(&face->glyph->outline, strength))
        add(" error\n");
    else {
        describe_outline(&face->glyph->outline, 0);
        add("\n");
    }
}

/* Do one request.
 *
 * Parameters:
 *   command: the command.
 *   settings: the settings of the command.
 *   data, size: the data. The function keeps the data of a font.
 *
 * Returns 1 if there was no error.
 */
static int run(const char *command, const char *settings, FT_Byte *data, FT_Long size) {
    static FT_Byte *font;
    long v[6] = {0};
    sscanf(settings, "%ld %ld %ld %ld %ld %ld", v, v + 1, v + 2, v + 3, v + 4, v + 5);
    if (!strcmp(command, "open")) {
        if (face)
            FT_Done_Face(face);
        free(font);
        font = data;
        face = NULL;
        if (FT_New_Memory_Face(library, data, size, v[0], &face))
            return 0;
        describe_font();
        return 1;
    }
    if (!strcmp(command, "attach")) {
        FT_Open_Args args = {.flags = FT_OPEN_MEMORY, .memory_base = data, .memory_size = size};
        int failed = FT_Attach_Stream(face, &args);
        free(data);
        if (!failed)
            describe_font();
        return !failed;
    }
    free(data);
    if (!strcmp(command, "size") || !strcmp(command, "line")) {
        FT_Size_RequestRec request = {.type = FT_SIZE_REQUEST_TYPE_REAL_DIM, .height = v[0]};
        if (command[0] == 's' ? FT_Set_Char_Size(face, v[0], v[1], (FT_UInt)v[2], (FT_UInt)v[3])
                              : FT_Request_Size(face, &request))
            return 0;
        const FT_Size_Metrics *m = &face->size->metrics;
        add("%d %d %ld %ld %ld %ld %ld %ld\n", m->x_ppem, m->y_ppem, m->x_scale, m->y_scale, m->ascender, m->descender,
            m->height, m->max_advance);
    } else if (!strcmp(command, "matrix")) {
        FT_Matrix matrix = {v[0], v[1], v[2], v[3]};
        FT_Vector delta = {v[4], v[5]};
        FT_Set_Transform(face, &matrix, &delta);
    } else if (!strcmp(command, "kerning")) {
        for (long left = v[0]; left < v[1]; left += v[2])
            for (long right = v[0]; right < v[1]; right += v[2]) {
                FT_Vector k = {0, 0};
                FT_Get_Kerning(face, (FT_UInt)left, (FT_UInt)right, FT_KERNING_DEFAULT, &k);
                if (k.x || k.y)
                    add("%ld %ld %ld %ld\n", left, right, k.x, k.y);
            }
    } else if (!strcmp(command, "tables")) {
        describe_tables();
    } else if (!strcmp(command, "shapes")) {
        for (long glyph = v[1]; glyph < v[2]; glyph += v[3])
            describe_shapes((FT_UInt)glyph, (int)v[0], v[4]);
    } else {
        for (long glyph = v[1]; glyph < v[2]; glyph += v[3])
            describe_glyph((FT_UInt)glyph, (int)v[0], (int)v[4]);
    }
    return 1;
}

int main(void) {
    char line[1024], command[16];
    long size;
    int start;
    if (FT_Init_FreeType(&library))
        return 1;
    while (fgets(line, sizeof line, stdin)) {
        if (sscanf(line, "%15s %ld%n", command, &size, &start) != 2)
            return 1;
        FT_Byte *data = malloc((size_t)size + 1);
        if (!data || fread(data, 1, (size_t)size, stdin) != (size_t)size)
            return 1;
        length = 0;
        int status = run(command, line + start, data, size);
        printf("%d %zu\n", status, length);
        fwrite(text, 1, length, stdout);
        fflush(stdout);
    }
    return 0;
}
