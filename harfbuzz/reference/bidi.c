/* Give the results of the C library FriBidi for texts.
 *
 * Each line of the standard input is a request: DIRECTION BRACKETS CHARACTERS.
 * DIRECTION is L, R or N (automatic). BRACKETS is 1 for the rule for pairs of
 * brackets. CHARACTERS has hexadecimal numbers with a space between them.
 *
 * The answer has one line with these parts, which have the separator "|":
 *   the direction of the paragraph (L, R or N)
 *   the level of each character
 *   the characters after the function for shapes
 *   the characters after the order changed, with the flags of libass
 *   the original position of each character
 *   the characters after the order changed, with the flags of the filter drawtext
 */
#include <fribidi.h>
#include <stdio.h>
#include <stdlib.h>
#include <string.h>

#define MAX_LENGTH 4096

/* Write numbers in hexadecimal.
 *
 * values has the numbers. n is their quantity. */
static void write_characters(const FriBidiChar *values, int n)
{
    putchar('|');
    for (int i = 0; i < n; i++)
        printf("%s%X", i ? " " : "", values[i]);
}

int main(void)
{
    static char line[MAX_LENGTH * 8];
    static FriBidiChar text[MAX_LENGTH], copy[MAX_LENGTH];
    static FriBidiCharType types[MAX_LENGTH];
    static FriBidiBracketType brackets[MAX_LENGTH];
    static FriBidiLevel levels[MAX_LENGTH], line_levels[MAX_LENGTH];
    static FriBidiArabicProp properties[MAX_LENGTH];
    static FriBidiStrIndex map[MAX_LENGTH];

    while (fgets(line, sizeof line, stdin)) {
        FriBidiParType direction = line[0] == 'L' ? FRIBIDI_PAR_LTR : line[0] == 'R' ? FRIBIDI_PAR_RTL : FRIBIDI_PAR_ON;
        int use_brackets = line[2] == '1', n = 0;
        for (char *token = strtok(line + 3, " \n"); token && n < MAX_LENGTH; token = strtok(NULL, " \n"))
            text[n++] = strtoul(token, NULL, 16);

        fribidi_get_bidi_types(text, n, types);
        fribidi_get_bracket_types(text, n, types, brackets);
        if (!fribidi_get_par_embedding_levels_ex(types, use_brackets ? brackets : NULL, n, &direction, levels))
            return 1;
        printf("%c|", direction == FRIBIDI_PAR_LTR ? 'L' : direction == FRIBIDI_PAR_RTL ? 'R' : 'N');
        for (int i = 0; i < n; i++)
            printf("%s%d", i ? " " : "", levels[i]);

        fribidi_get_joining_types(text, n, properties);
        fribidi_join_arabic(types, n, levels, properties);
        fribidi_shape(FRIBIDI_FLAGS_DEFAULT | FRIBIDI_FLAGS_ARABIC, levels, n, properties, text);
        write_characters(text, n);

        for (int i = 0; i < n; i++)
            map[i] = i;
        memcpy(copy, text, n * sizeof *text);
        memcpy(line_levels, levels, n * sizeof *levels);
        if (n && !fribidi_reorder_line(0, types, n, 0, direction, line_levels, copy, map))
            return 1;
        write_characters(copy, n);
        putchar('|');
        for (int i = 0; i < n; i++)
            printf("%s%d", i ? " " : "", map[i]);

        memcpy(copy, text, n * sizeof *text);
        if (n && !fribidi_reorder_line(FRIBIDI_FLAGS_DEFAULT | FRIBIDI_FLAGS_ARABIC, types, n, 0, direction, levels,
                                       copy, NULL))
            return 1;
        write_characters(copy, n);
        putchar('\n');
        fflush(stdout);
    }
    return 0;
}
