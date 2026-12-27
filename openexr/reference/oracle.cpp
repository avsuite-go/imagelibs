// Use of this source code is governed by the BSD license in the LICENSE file.

// This program reads and writes files with the C library, for the tests.
//
// A request is a line "COMMAND SIZE SETTINGS" and SIZE bytes. The answer is a line "STATUS SIZE" and SIZE bytes. STATUS is 1 or 0. All
// numbers in the bytes have 32 bits and the lowest byte first.
//
//   read   The bytes are a file. The answer has the description of each part and the samples of each chunk.
//   write  The bytes are the samples of each channel, one after the other. The answer is a file.
//          SETTINGS: x0 y0 x1 y1 compression level tileWidth tileHeight mode round parts NAME:TYPE:LINEAR:XSAMPLING:YSAMPLING,...
//          The file has scan lines if tileWidth is 0. The parameter parts is the number of equal parts.
//   time   As write, but the answer is the time to write and to read the file, in nanoseconds. Each number has 64 bits.
//   rgba   The bytes are pixels with four numbers of the type half. The answer is a file. SETTINGS: width height compression channels

#include <ImfArray.h>
#include <ImfChannelList.h>
#include <ImfFrameBuffer.h>
#include <ImfHeader.h>
#include <ImfIO.h>
#include <ImfMultiPartOutputFile.h>
#include <ImfOutputFile.h>
#include <ImfOutputPart.h>
#include <ImfPartType.h>
#include <ImfRgbaFile.h>
#include <ImfTiledOutputFile.h>
#include <ImfTiledOutputPart.h>
#include <openexr.h>

#include <chrono>
#include <cstdio>
#include <cstdlib>
#include <cstring>
#include <iostream>
#include <sstream>
#include <string>
#include <vector>
#include <sys/wait.h>
#include <unistd.h>

using namespace OPENEXR_IMF_NAMESPACE;
using namespace IMATH_NAMESPACE;

// Memory is a file in memory for the C++ library.
class Memory : public OStream {
public:
    Memory() : OStream("memory") {}
    void write(const char c[], int n) override {
        if (data.size() < position + n) data.resize(position + n);
        memcpy(&data[position], c, n);
        position += n;
    }
    uint64_t tellp() override { return position; }
    void seekp(uint64_t p) override { position = p; }
    std::string data;
    uint64_t position = 0;
};

// put adds a number or a text to the answer.
static void put(std::string& out, int32_t v) { out.append(reinterpret_cast<char*>(&v), 4); }
static void put(std::string& out, float v) { out.append(reinterpret_cast<char*>(&v), 4); }
static void put(std::string& out, const char* s) {
    put(out, int32_t(strlen(s)));
    out += s;
}

static int64_t read_memory(exr_const_context_t, void* user, void* buffer, uint64_t size, uint64_t offset,
                           exr_stream_error_func_ptr_t) {
    const std::string& in = *static_cast<std::string*>(user);
    if (offset >= in.size()) return 0;
    size = std::min<uint64_t>(size, in.size() - offset);
    memcpy(buffer, in.data() + offset, size);
    return size;
}
static int64_t memory_size(exr_const_context_t, void* user) { return static_cast<std::string*>(user)->size(); }
static void ignore_error(exr_const_context_t, exr_result_t, const char*) {}

// read_chunk adds the samples of a chunk to the answer.
static void read_chunk(std::string& out, exr_context_t file, int part, exr_result_t status, const exr_chunk_info_t& info) {
    exr_decode_pipeline_t decoder = EXR_DECODE_PIPELINE_INITIALIZER;
    if (status == EXR_ERR_SUCCESS) status = exr_decoding_initialize(file, part, &info, &decoder);
    if (status == EXR_ERR_SUCCESS) status = exr_decoding_choose_default_routines(file, part, &decoder);
    decoder.unpack_and_convert_fn = nullptr;
    if (status == EXR_ERR_SUCCESS) status = exr_decoding_run(file, part, &decoder);
    put(out, status == EXR_ERR_SUCCESS ? 1 : 0);
    if (status == EXR_ERR_SUCCESS) {
        put(out, int32_t(info.unpacked_size));
        const void* data = info.packed_size == info.unpacked_size ? decoder.packed_buffer : decoder.unpacked_buffer;
        out.append(static_cast<const char*>(data), info.unpacked_size);
    }
    exr_decoding_destroy(file, &decoder);
}

static bool read(std::string& in, std::string& out) {
    exr_context_initializer_t options = EXR_DEFAULT_CONTEXT_INITIALIZER;
    options.user_data = &in;
    options.read_fn = read_memory;
    options.size_fn = memory_size;
    options.error_handler_fn = ignore_error;
    options.max_image_width = options.max_image_height = 20000;
    exr_context_t file;
    if (exr_start_read(&file, "memory", &options) != EXR_ERR_SUCCESS) return false;
    int parts = 0;
    exr_get_count(file, &parts);
    put(out, parts);
    for (int p = 0; p < parts; p++) {
        exr_storage_t storage = EXR_STORAGE_LAST_TYPE;
        exr_compression_t compression;
        exr_lineorder_t order;
        exr_attr_box2i_t window, display;
        exr_attr_v2f_t center;
        float aspect, width;
        const exr_attr_chlist_t* channels;
        exr_get_storage(file, p, &storage);
        exr_get_compression(file, p, &compression);
        exr_get_lineorder(file, p, &order);
        exr_get_data_window(file, p, &window);
        exr_get_display_window(file, p, &display);
        exr_get_pixel_aspect_ratio(file, p, &aspect);
        exr_get_screen_window_center(file, p, &center);
        exr_get_screen_window_width(file, p, &width);
        exr_get_channels(file, p, &channels);
        for (int v : {int(storage), int(compression), int(order), window.min.x, window.min.y, window.max.x, window.max.y,
                      display.min.x, display.min.y, display.max.x, display.max.y})
            put(out, v);
        for (float v : {aspect, center.x, center.y, width}) put(out, v);
        put(out, int32_t(channels->num_channels));
        for (int c = 0; c < channels->num_channels; c++) {
            const exr_attr_chlist_entry_t& e = channels->entries[c];
            put(out, e.name.str);
            for (int v : {int(e.pixel_type), int(e.p_linear), e.x_sampling, e.y_sampling}) put(out, v);
        }
        exr_chunk_info_t info;
        if (storage == EXR_STORAGE_SCANLINE) {
            int32_t rows;
            exr_get_scanlines_per_chunk(file, p, &rows);
            put(out, (window.max.y - window.min.y) / rows + 1);
            for (int64_t y = window.min.y; y <= window.max.y; y += rows) {
                exr_result_t status = exr_read_scanline_chunk_info(file, p, int(y), &info);
                read_chunk(out, file, p, status, info);
            }
        } else if (storage == EXR_STORAGE_TILED) {
            int32_t levels_x, levels_y, columns, rows, count = 0;
            uint32_t w, h;
            exr_tile_level_mode_t mode;
            exr_tile_round_mode_t round;
            exr_get_tile_descriptor(file, p, &w, &h, &mode, &round);
            exr_get_tile_levels(file, p, &levels_x, &levels_y);
            exr_get_chunk_count(file, p, &count);
            put(out, count);
            for (int ly = 0; ly < levels_y; ly++)
                for (int lx = 0; lx < levels_x; lx++) {
                    if (mode != EXR_TILE_RIPMAP_LEVELS && lx != ly) continue;
                    exr_get_tile_counts(file, p, lx, ly, &columns, &rows);
                    for (int y = 0; y < rows; y++)
                        for (int x = 0; x < columns; x++) {
                            exr_result_t status = exr_read_tile_chunk_info(file, p, x, y, lx, ly, &info);
                            read_chunk(out, file, p, status, info);
                        }
                }
        } else {
            put(out, 0);
        }
    }
    exr_finish(&file);
    return true;
}

static bool write(std::istream& settings, const std::string& in, std::string& out) {
    Box2i window;
    int compression, tileWidth, tileHeight, mode, round, parts;
    float level;
    std::string list;
    settings >> window.min.x >> window.min.y >> window.max.x >> window.max.y >> compression >> level >> tileWidth >> tileHeight >>
        mode >> round >> parts >> list;
    Header header(window, window);
    header.compression() = Compression(compression);
    header.dwaCompressionLevel() = level;
    FrameBuffer frame;
    char* data = const_cast<char*>(in.data());
    std::istringstream names(list);
    for (std::string item; std::getline(names, item, ',');) {
        std::istringstream fields(item);
        std::string name, value;
        int v[4];
        std::getline(fields, name, ':');
        for (int& n : v) {
            std::getline(fields, value, ':');
            n = std::stoi(value);
        }
        header.channels().insert(name, Channel(PixelType(v[0]), v[2], v[3], v[1] != 0));
        int size = v[0] == HALF ? 2 : 4;
        ptrdiff_t stride = ptrdiff_t(window.max.x - window.min.x + 1) / v[2] * size;
        char* base = data - window.min.x / v[2] * size - window.min.y / v[3] * stride;
        frame.insert(name, Slice(PixelType(v[0]), base, size, stride, v[2], v[3]));
        data += stride * ((window.max.y - window.min.y + 1) / v[3]);
    }
    if (tileWidth > 0) header.setTileDescription(TileDescription(tileWidth, tileHeight, LevelMode(mode), LevelRoundingMode(round)));

    Memory memory;
    // tiles writes all levels. Each level has the first pixels of the picture.
    auto tiles = [&](auto& file) {
        file.setFrameBuffer(frame);
        for (int y = 0; y < file.numYLevels(); y++)
            for (int x = 0; x < file.numXLevels(); x++)
                if (mode == RIPMAP_LEVELS || x == y) file.writeTiles(0, file.numXTiles(x) - 1, 0, file.numYTiles(y) - 1, x, y);
    };
    int rows = window.max.y - window.min.y + 1;
    if (parts > 1) {
        std::vector<Header> headers;
        for (int i = 0; i < parts; i++) {
            header.setName("part " + std::to_string(i));
            header.setType(tileWidth > 0 ? TILEDIMAGE : SCANLINEIMAGE);
            headers.push_back(header);
        }
        MultiPartOutputFile file(memory, headers.data(), parts);
        for (int i = 0; i < parts; i++) {
            if (tileWidth > 0) {
                TiledOutputPart part(file, i);
                tiles(part);
            } else {
                OutputPart part(file, i);
                part.setFrameBuffer(frame);
                part.writePixels(rows);
            }
        }
    } else if (tileWidth > 0) {
        TiledOutputFile file(memory, header);
        tiles(file);
    } else {
        OutputFile file(memory, header);
        file.setFrameBuffer(frame);
        file.writePixels(rows);
    }
    out = memory.data;
    return true;
}

static bool rgba(std::istream& settings, const std::string& in, std::string& out) {
    int width, height, compression, channels;
    settings >> width >> height >> compression >> channels;
    Memory memory;
    {
        Header header(width, height);
        header.compression() = Compression(compression);
        RgbaOutputFile file(memory, header, RgbaChannels(channels));
        file.setFrameBuffer(reinterpret_cast<const Rgba*>(in.data()), 1, width);
        file.writePixels(height);
    }
    out = memory.data;
    return true;
}

// measure writes and reads a file.
static bool measure(std::istream& settings, const std::string& in, std::string& out) {
    using Clock = std::chrono::steady_clock;
    std::string file, samples;
    Clock::time_point start = Clock::now();
    write(settings, in, file);
    Clock::time_point middle = Clock::now();
    read(file, samples);
    Clock::time_point end = Clock::now();
    for (int64_t n : {std::chrono::nanoseconds(middle - start).count(), std::chrono::nanoseconds(end - middle).count()})
        out.append(reinterpret_cast<char*>(&n), 8);
    return true;
}

int main() {
    for (std::string line; std::getline(std::cin, line);) {
        std::istringstream settings(line);
        std::string command, in, out;
        size_t size;
        settings >> command >> size;
        in.resize(size);
        std::cin.read(&in[0], size);
        // A damaged file can stop the library. Thus each request has its own process.
        pid_t child = fork();
        if (child == 0) {
            bool ok = false;
            try {
                ok = command == "read"    ? read(in, out)
                     : command == "write" ? write(settings, in, out)
                     : command == "time"  ? measure(settings, in, out)
                                          : rgba(settings, in, out);
            } catch (const std::exception& e) {
                std::cerr << e.what() << "\n";
            }
            if (!ok) out.clear();
            printf("%d %zu\n", ok, out.size());
            fwrite(out.data(), 1, out.size(), stdout);
            fflush(stdout);
            _exit(0);
        }
        int status = 0;
        waitpid(child, &status, 0);
        if (status != 0) {
            printf("0 0\n");
            fflush(stdout);
        }
    }
}
