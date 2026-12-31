// Finds the line breaks of texts with libunibreak. The test of the package linebreak compares its results with those
// of this program.
//
// Each line of the standard input has a language or "-", the number of characters, and the characters as numbers. The
// program writes one line with a digit for each character: the constants LINEBREAK_ of the library.
#include <linebreak.h>
#include <stdio.h>
#include <stdlib.h>

int main(void) {
    char language[32];
    int count;
    init_linebreak();
    while (scanf("%31s %d", language, &count) == 2) {
        utf32_t *text = calloc(count + 1, sizeof(*text));
        char *breaks = calloc(count + 1, 1);
        for (int i = 0; i < count; i++)
            if (scanf("%u", &text[i]) != 1)
                return 1;
        set_linebreaks_utf32(text, count, language[0] == '-' ? "" : language, breaks);
        for (int i = 0; i < count; i++)
            putchar('0' + breaks[i]);
        putchar('\n');
        free(text);
        free(breaks);
    }
    return 0;
}
