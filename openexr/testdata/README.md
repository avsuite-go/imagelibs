# Test data

The C library OpenEXR 3.5.5 wrote these files. The pictures come from the function `newPicture` in the tests.

| File | Contents |
| --- | --- |
| `tiles_mipmap_piz.exr` | Tiles with smaller copies, method PIZ, 32-bit numbers |
| `tiles_ripmap_dwaa.exr` | Tiles with smaller copies in each direction, method DWAA |
| `parts_dwab.exr` | Two parts with channels of all types, method DWAB |
| `parts_tiles_pxr24.exr` | Two parts with tiles, method PXR24 |
| `luma_b44a.exr`, `luma_zip.exr` | Brightness and color differences with sampling |
| `rle.exr` | Runs of equal bytes |
