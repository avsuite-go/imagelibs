# Licensing

Each directory with a library is a separate Go module, and has the licence of the original library. There is no licence for the repository as a whole.

| Module | Origin | Licence | Text |
| --- | --- | --- | --- |
| `ass` | libass, libunibreak, Arm Optimized Routines and the Unicode Character Database | ISC, zlib, MIT and Unicode-3.0 | [ass/LICENSE](ass/LICENSE) |
| `freetype` | FreeType | FreeType Project License | [freetype/LICENSE](freetype/LICENSE), [freetype/NOTICE](freetype/NOTICE) |
| `harfbuzz` | HarfBuzz, go-text/typesetting and the Unicode Character Database | MIT, BSD-3-Clause and Unicode-3.0 | [harfbuzz/LICENSE](harfbuzz/LICENSE) |
| `jpeg` | libjpeg-turbo | IJG and BSD-3-Clause | [jpeg/LICENSE](jpeg/LICENSE), [jpeg/README.ijg](jpeg/README.ijg) |
| `jxl` | libjxl, gojxl and Brotli | BSD (3 clauses) and MIT | [jxl/LICENSE](jxl/LICENSE) |
| `lcms` | Little CMS, golittlecms and Arm Optimized Routines | MIT | [lcms/LICENSE](lcms/LICENSE) |
| `openexr` | OpenEXR and Imath | BSD-3-Clause | [openexr/LICENSE](openexr/LICENSE) |
| `openjpeg` | OpenJPEG | BSD-2-Clause | [openjpeg/LICENSE](openjpeg/LICENSE) |
| `webp` | libwebp and Arm Optimized Routines | BSD-3-Clause with a grant of patents, and MIT | [webp/LICENSE](webp/LICENSE), [webp/PATENTS](webp/PATENTS) |
| `tools` | Written for this repository | MIT | [tools/LICENSE](tools/LICENSE) |

The files outside these modules, such as the scripts and the CI configuration, have the same licence as `tools`.

## If you distribute a program

Include the copyright notice and the licence text of each library that your program contains.

The FreeType Project License has one more condition: the documentation of your program must say that it uses FreeType. The file `freetype/NOTICE` has the sentence for this. The other licence of FreeType is the GPL, and this repository does not use it.

This page is a summary and not legal advice. The licence texts have priority.

## If you contribute

- Keep the original copyright notice in each file that you port or copy.
- Add a line with the path of the original file and the version of the library.
- Do not add code with the GPL or the LGPL. Thus do not copy code from FFmpeg or ffmpeg-go. The plugins of Little CMS have GPL version 3, and are not permitted.
- Do not copy code from ImageMagick or PictureMagic, because their licence has more conditions.
- Add each new module to the table on this page.
