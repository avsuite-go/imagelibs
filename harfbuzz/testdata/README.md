# Test fonts

These fonts have only the characters that the tests use.

| File | Origin | Licence |
| --- | --- | --- |
| `arabic.ttf` | DejaVu Sans 2.37 | Bitstream Vera and Arev licences, [text](https://github.com/dejavu-fonts/dejavu-fonts/blob/version_2_37/LICENSE) |
| `devanagari.ttf` | Noto Sans Devanagari 2.000 | SIL Open Font License 1.1, [text](https://openfontlicense.org) |

The fonts have different names here, because their licences do not permit the original names for a changed font. The program `pyftsubset` of fontTools removed the other characters, with the options `--no-hinting --layout-features='*' --obfuscate-names`.

The files `arabic.txt` and `devanagari.txt` have the answers of the C library for the texts of `TestGolden`. This command writes them again:

```
IMAGELIBS_REFERENCE=$PWD/.reference go test ./harfbuzz -run TestGolden -update
```
