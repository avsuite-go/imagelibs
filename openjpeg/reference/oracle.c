// Use of this source code is governed by the BSD license in the LICENSE file.

// This program lets the tests use the C library. It reads requests from the standard
// input and writes the results to the standard output, until the input ends.
//
// A request is a line with a command, the number of data bytes and settings, then the
// data:
//
//     encode 1024 x1=16 y1=16 comps=1:1:8:0 rates=20,0
//     decode 2000 reduce=1
//
// The result is a line with a status (1 is success) and the number of data bytes, then
// the data. All samples and all numbers in the data are 32 bits, little endian.

#include <openjpeg.h>
#include <stdarg.h>
#include <stdio.h>
#include <stdlib.h>
#include <string.h>
#include <sys/wait.h>
#include <unistd.h>

// buffer is a growing area of memory. It is also the file that the library uses.
typedef struct {
    unsigned char* data;
    size_t size, capacity, pos;
} buffer;

static void fail(const char* message) {
    fprintf(stderr, "oracle: %s\n", message);
    exit(2);
}

static void reserve(buffer* b, size_t size) {
    if (size > b->capacity) {
        b->capacity = size * 2;
        b->data = realloc(b->data, b->capacity);
        if (!b->data) fail("no memory");
    }
}

static void put(buffer* b, const void* data, size_t size) {
    reserve(b, b->size + size);
    memcpy(b->data + b->size, data, size);
    b->size += size;
}

static void put_int(buffer* b, OPJ_INT32 v) { put(b, &v, 4); }

static OPJ_SIZE_T stream_read(void* out, OPJ_SIZE_T n, void* user) {
    buffer* b = user;
    if (b->pos >= b->size) return (OPJ_SIZE_T)-1;
    if (n > b->size - b->pos) n = b->size - b->pos;
    memcpy(out, b->data + b->pos, n);
    b->pos += n;
    return n;
}

static OPJ_SIZE_T stream_write(void* in, OPJ_SIZE_T n, void* user) {
    buffer* b = user;
    reserve(b, b->pos + n);
    memcpy(b->data + b->pos, in, n);
    b->pos += n;
    if (b->pos > b->size) b->size = b->pos;
    return n;
}

static OPJ_OFF_T stream_skip(OPJ_OFF_T n, void* user) {
    buffer* b = user;
    b->pos += n;
    return n;
}

static OPJ_BOOL stream_seek(OPJ_OFF_T pos, void* user) {
    ((buffer*)user)->pos = pos;
    return OPJ_TRUE;
}

static opj_stream_t* open_stream(buffer* b, OPJ_BOOL input) {
    opj_stream_t* s = opj_stream_create(1 << 20, input);
    opj_stream_set_user_data(s, b, NULL);
    opj_stream_set_user_data_length(s, input ? b->size : 0);
    opj_stream_set_read_function(s, stream_read);
    opj_stream_set_write_function(s, stream_write);
    opj_stream_set_skip_function(s, stream_skip);
    opj_stream_set_seek_function(s, stream_seek);
    return s;
}

static void message(const char* text, void* user) {
    if (user) fputs(text, stderr);
}

// setting gives the value of a setting, or NULL.
static const char* setting(const char* line, const char* name) {
    size_t n = strlen(name);
    for (const char* p = strchr(line, ' '); p; p = strchr(p + 1, ' ')) {
        if (!strncmp(p + 1, name, n) && p[1 + n] == '=') return p + 2 + n;
    }
    return NULL;
}

static int number(const char* line, const char* name, int otherwise) {
    const char* v = setting(line, name);
    return v ? (int)strtol(v, NULL, 0) : otherwise;
}

// numbers reads a list like 1,2,3 or 1:2,3:4 into an array of int or of float. The result is the
// quantity.
static int numbers(const char* line, const char* name, int* ints, float* floats, int limit) {
    const char* p = setting(line, name);
    int n = 0;
    while (p && *p && *p != ' ' && *p != '\n' && n < limit) {
        char* end;
        if (ints) ints[n++] = (int)strtol(p, &end, 0);
        else floats[n++] = strtof(p, &end);
        if (*end != ',' && *end != ':') break;
        p = end + 1;
    }
    return n;
}

static void add_messages(opj_codec_t* c) {
    void* user = getenv("ORACLE_VERBOSE");
    opj_set_error_handler(c, message, user);
    opj_set_warning_handler(c, message, user);
}

static OPJ_BOOL encode(const char* line, buffer* in, buffer* out) {
    opj_cparameters_t p;
    opj_set_default_encoder_parameters(&p);
    p.numresolution = number(line, "resolutions", p.numresolution);
    p.cblockw_init = number(line, "blockw", p.cblockw_init);
    p.cblockh_init = number(line, "blockh", p.cblockh_init);
    p.mode = number(line, "mode", 0);
    p.irreversible = number(line, "irreversible", 0);
    p.prog_order = number(line, "order", 0);
    p.csty = number(line, "style", 0);
    p.tcp_mct = number(line, "mct", 0);
    p.rsiz = number(line, "profile", 0);
    p.max_comp_size = number(line, "maxcomponent", 0);
    p.max_cs_size = number(line, "maxstream", 0);
    p.roi_compno = number(line, "roicomponent", -1);
    p.roi_shift = number(line, "roishift", 0);
    p.cp_tdx = number(line, "tilew", 0);
    p.cp_tdy = number(line, "tileh", 0);
    p.cp_tx0 = number(line, "tilex", 0);
    p.cp_ty0 = number(line, "tiley", 0);
    p.tile_size_on = p.cp_tdx > 0;
    const char* parts = setting(line, "parts");
    if (parts) {
        p.tp_on = 1;
        p.tp_flag = *parts;
    }
    int n = numbers(line, "rates", NULL, p.tcp_rates, 100);
    if (n > 0) {
        p.tcp_numlayers = n;
        p.cp_disto_alloc = 1;
    }
    n = numbers(line, "quality", NULL, p.tcp_distoratio, 100);
    if (n > 0) {
        p.tcp_numlayers = n;
        p.cp_fixed_quality = 1;
    }
    p.res_spec = numbers(line, "precw", p.prcw_init, NULL, OPJ_J2K_MAXRLVLS);
    numbers(line, "prech", p.prch_init, NULL, OPJ_J2K_MAXRLVLS);
    int changes[32 * 7];
    n = numbers(line, "changes", changes, NULL, 32 * 7) / 7;
    for (int i = 0; i < n; i++) {
        int* c = changes + 7 * i;
        opj_poc_t* poc = &p.POC[i];
        poc->tile = c[0];
        poc->resno0 = c[1];
        poc->compno0 = c[2];
        poc->layno1 = c[3];
        poc->resno1 = c[4];
        poc->compno1 = c[5];
        poc->prg1 = c[6];
    }
    p.numpocs = n;
    int matrix[10 * 33 * 3];
    n = numbers(line, "planes", matrix, NULL, 10 * 33 * 3);
    if (n > 0) {
        p.cp_fixed_alloc = 1;
        p.cp_matrice = matrix;
        p.tcp_numlayers = n / (3 * p.numresolution);
    }

    enum { MAX_COMPONENTS = 400 };
    int layout[5 * MAX_COMPONENTS];
    int numcomps = numbers(line, "comps", layout, NULL, 5 * MAX_COMPONENTS) / 5;
    opj_image_cmptparm_t cp[MAX_COMPONENTS];
    memset(cp, 0, sizeof cp);
    int x0 = number(line, "x0", 0), y0 = number(line, "y0", 0), x1 = number(line, "x1", 0), y1 = number(line, "y1", 0);
    for (int i = 0; i < numcomps; i++) {
        int* c = layout + 5 * i;
        cp[i].dx = c[0];
        cp[i].dy = c[1];
        cp[i].prec = c[2];
        cp[i].sgnd = c[3];
        cp[i].w = (x1 + c[0] - 1) / c[0] - (x0 + c[0] - 1) / c[0];
        cp[i].h = (y1 + c[1] - 1) / c[1] - (y0 + c[1] - 1) / c[1];
    }
    opj_image_t* image = opj_image_create(numcomps, cp, number(line, "color", OPJ_CLRSPC_SRGB));
    image->x0 = x0;
    image->y0 = y0;
    image->x1 = x1;
    image->y1 = y1;
    size_t pos = 0;
    for (int i = 0; i < numcomps; i++) {
        size_t size = (size_t)cp[i].w * cp[i].h * 4;
        if (pos + size > in->size) fail("not enough samples");
        memcpy(image->comps[i].data, in->data + pos, size);
        pos += size;
        image->comps[i].alpha = layout[5 * i + 4];
    }
    int profile = number(line, "icc", 0);
    if (profile > 0) {
        image->icc_profile_buf = malloc(profile);
        image->icc_profile_len = profile;
        memcpy(image->icc_profile_buf, in->data + pos, profile);
    }
    float custom[100];
    int shifts[10];
    if (numbers(line, "matrix", NULL, custom, 100) == numcomps * numcomps) {
        numbers(line, "shifts", shifts, NULL, 10);
        opj_set_MCT(&p, custom, shifts, numcomps);
    }

    opj_codec_t* codec = opj_create_compress(number(line, "file", 0) ? OPJ_CODEC_JP2 : OPJ_CODEC_J2K);
    add_messages(codec);
    int threads = number(line, "threads", 0);
    if (threads) opj_codec_set_threads(codec, threads);
    OPJ_BOOL ok = opj_setup_encoder(codec, &p, image);
    char guard[32];
    const char* extra[4] = {0};
    n = 0;
    if (number(line, "plt", 0)) extra[n++] = "PLT=YES";
    if (number(line, "tlm", 0)) extra[n++] = "TLM=YES";
    if (setting(line, "guard")) {
        snprintf(guard, sizeof guard, "GUARD_BITS=%d", number(line, "guard", 2));
        extra[n++] = guard;
    }
    if (ok && n) ok = opj_encoder_set_extra_options(codec, extra);
    opj_stream_t* s = open_stream(out, OPJ_FALSE);
    ok = ok && opj_start_compress(codec, image, s) && opj_encode(codec, s) && opj_end_compress(codec, s);
    opj_stream_destroy(s);
    opj_destroy_codec(codec);
    opj_image_destroy(image);
    return ok;
}

static OPJ_BOOL decode(const char* line, buffer* in, buffer* out) {
    opj_dparameters_t p;
    opj_set_default_decoder_parameters(&p);
    p.cp_reduce = number(line, "reduce", 0);
    p.cp_layer = number(line, "layers", 0);
    if (number(line, "nopalette", 0)) p.flags |= OPJ_DPARAMETERS_IGNORE_PCLR_CMAP_CDEF_FLAG;
    int is_file = in->size > 12 && in->data[4] == 'j';
    opj_codec_t* codec = opj_create_decompress(is_file ? OPJ_CODEC_JP2 : OPJ_CODEC_J2K);
    add_messages(codec);
    opj_stream_t* s = open_stream(in, OPJ_TRUE);
    opj_image_t* image = NULL;
    OPJ_BOOL ok = opj_setup_decoder(codec, &p);
    if (number(line, "lenient", 0)) opj_decoder_set_strict_mode(codec, OPJ_FALSE);
    int threads = number(line, "threads", 0);
    if (threads) opj_codec_set_threads(codec, threads);
    ok = ok && opj_read_header(s, codec, &image);
    int area[4] = {0};
    if (ok) {
        // Without this call, some versions of the library calculate an incorrect size.
        numbers(line, "area", area, NULL, 4);
        ok = opj_set_decode_area(codec, image, area[0], area[1], area[2], area[3]);
    }
    int comps[100];
    int n = numbers(line, "components", comps, NULL, 100);
    if (ok && n) ok = opj_set_decoded_components(codec, n, (OPJ_UINT32*)comps, OPJ_FALSE);
    ok = ok && opj_decode(codec, s, image) && opj_end_decompress(codec, s);
    if (ok) {
        put_int(out, image->x0);
        put_int(out, image->y0);
        put_int(out, image->x1);
        put_int(out, image->y1);
        put_int(out, image->color_space);
        put_int(out, image->icc_profile_len);
        put_int(out, image->numcomps);
        for (OPJ_UINT32 i = 0; i < image->numcomps; i++) {
            opj_image_comp_t* c = &image->comps[i];
            put_int(out, c->w);
            put_int(out, c->h);
            put_int(out, c->dx);
            put_int(out, c->dy);
            put_int(out, c->prec);
            put_int(out, c->sgnd);
            put_int(out, c->alpha);
        }
        put(out, image->icc_profile_buf, image->icc_profile_len);
        for (OPJ_UINT32 i = 0; i < image->numcomps; i++) {
            put(out, image->comps[i].data, (size_t)image->comps[i].w * image->comps[i].h * 4);
        }
    }
    opj_stream_destroy(s);
    opj_destroy_codec(codec);
    opj_image_destroy(image);
    return ok;
}

int main(void) {
    char* line = NULL;
    size_t capacity = 0;
    while (getline(&line, &capacity, stdin) > 0) {
        char* size = strchr(line, ' ');
        if (!size) fail("the request has no size");
        buffer in = {0}, out = {0};
        in.size = strtoul(size, NULL, 10);
        in.data = malloc(in.size + 1);
        if (fread(in.data, 1, in.size, stdin) != in.size) fail("the request is not complete");
        // The library stops with a memory error for some settings. Thus each request has
        // its own process.
        pid_t child = fork();
        if (child == 0) {
            OPJ_BOOL ok = line[0] == 'e' ? encode(line, &in, &out) : decode(line, &in, &out);
            if (!ok) out.size = 0;
            printf("%d %zu\n", ok, out.size);
            fwrite(out.data, 1, out.size, stdout);
            fflush(stdout);
            _exit(0);
        }
        int status = 0;
        waitpid(child, &status, 0);
        if (status != 0) {
            printf("0 0\n");
            fflush(stdout);
        }
        free(in.data);
    }
    return 0;
}
