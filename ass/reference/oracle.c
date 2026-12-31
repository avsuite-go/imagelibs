// Draws subtitles with libass. The tests of the Go module compare their results with those of this program.
//
// Usage: oracle FONT_DIRECTORY
//
// The standard input has any number of requests. A request is a line with these numbers, and then the data:
//   script_size overrides_size chunks width height storage_width storage_height pixel_aspect simple features times
// The data has the script, the lines that replace values in it, the events, and the times. An event is a line with the size, the start and the duration,
// and then the text. A time is a line with the milliseconds. The values of features are bits: pairs of brackets,
// the whole text, and the line breaks of Unicode.
//
// The program writes these 32-bit numbers for each time: the number of images, and then for each image the position,
// the size and the color. The pixels of the image are after them.
#include <ass/ass.h>
#include <stdint.h>
#include <stdio.h>
#include <stdlib.h>
#include <string.h>

// Ignore the messages of the library.
static void ignore(int level, const char *format, va_list arguments, void *data) {}

// Write a 32-bit number with the least significant byte first.
static void put(uint32_t v) {
    for (int i = 0; i < 4; i++)
        putchar(v >> 8 * i & 255);
}

// Read bytes from the standard input. The result has a zero byte at the end.
static char *get(size_t size) {
    char *data = calloc(size + 1, 1);
    if (fread(data, 1, size, stdin) != size)
        exit(1);
    return data;
}

int main(int argc, char **argv) {
    if (argc < 2)
        return 2;
    long size, overrides_size;
    int chunks, width, height, storage_width, storage_height, simple, features, times;
    double aspect;
    while (scanf("%ld %ld %d %d %d %d %d %lf %d %d %d", &size, &overrides_size, &chunks, &width, &height, &storage_width, &storage_height,
                 &aspect, &simple, &features, &times) == 11) {
        getchar();
        ASS_Library *library = ass_library_init();
        ass_set_message_cb(library, ignore, NULL);
        ass_set_extract_fonts(library, 1);
        ass_set_fonts_dir(library, argv[1]);
        ASS_Renderer *renderer = ass_renderer_init(library);
        ass_set_frame_size(renderer, width, height);
        ass_set_storage_size(renderer, storage_width, storage_height);
        ass_set_pixel_aspect(renderer, aspect);
        ass_set_shaper(renderer, simple ? ASS_SHAPING_SIMPLE : ASS_SHAPING_COMPLEX);

        char *script = get(size);
        char *overrides = get(overrides_size), *list[100] = {0};
        for (char *line = strtok(overrides, "\n"), **p = list; line; line = strtok(NULL, "\n"))
            *p++ = line;
        ass_set_style_overrides(library, list);
        ASS_Track *track;
        if (chunks) {
            track = ass_new_track(library);
            ass_process_codec_private(track, script, size);
        } else {
            track = ass_read_memory(library, script, size, NULL);
        }
        for (int i = 0; i < chunks; i++) {
            long length;
            long long start, duration;
            if (scanf("%ld %lld %lld", &length, &start, &duration) != 3)
                return 1;
            getchar();
            char *text = get(length);
            ass_process_chunk(track, text, length, start, duration);
            free(text);
        }
        ass_set_fonts(renderer, NULL, NULL, ASS_FONTPROVIDER_NONE, NULL, 0);
        if (track) {
            const ASS_Feature all[] = {ASS_FEATURE_BIDI_BRACKETS, ASS_FEATURE_WHOLE_TEXT_LAYOUT, ASS_FEATURE_WRAP_UNICODE};
            for (int i = 0; i < 3; i++)
                if (features >> i & 1)
                    ass_track_set_feature(track, all[i], 1);
        }
        for (int i = 0; i < times; i++) {
            long long now;
            if (scanf("%lld", &now) != 1)
                return 1;
            ASS_Image *images = track ? ass_render_frame(renderer, track, now, NULL) : NULL;
            uint32_t count = 0;
            for (ASS_Image *image = images; image; image = image->next)
                count += image->w > 0 && image->h > 0;
            put(count);
            for (ASS_Image *image = images; image; image = image->next) {
                if (image->w <= 0 || image->h <= 0)
                    continue;
                put(image->dst_x);
                put(image->dst_y);
                put(image->w);
                put(image->h);
                put(image->color);
                for (int y = 0; y < image->h; y++)
                    fwrite(image->bitmap + y * image->stride, 1, image->w, stdout);
            }
        }
        fflush(stdout);
        if (track)
            ass_free_track(track);
        free(script);
        free(overrides);
        ass_renderer_done(renderer);
        ass_library_done(library);
    }
    return 0;
}
