// picman_webp: WebP encoding for Picman (libwebp, statically linked). Used for
// lossless screenshots and graphics, where WebP's lossless mode is the
// smallest; ICC/EXIF/XMP are kept through libwebpmux.
#include <stdlib.h>
#include <string.h>
#include <webp/encode.h>
#include <webp/mux.h>

#define EXPORT __attribute__((visibility("default")))

EXPORT void picman_webp_free(void *p) { free(p); }

// picman_webp_encode encodes non-premultiplied RGBA8. lossless uses level
// 0-9 (9 = smallest); otherwise quality 0-100. Returns 0 on success.
EXPORT int picman_webp_encode(const uint8_t *rgba, int w, int h, int stride, int lossless, int level, float quality,
                              const uint8_t *icc, size_t iccLen, const uint8_t *exif, size_t exifLen,
                              const uint8_t *xmp, size_t xmpLen, uint8_t **out, size_t *outLen) {
  *out = NULL;
  *outLen = 0;
  WebPConfig cfg;
  if (!WebPConfigInit(&cfg)) return -1;
  if (lossless) {
    if (!WebPConfigLosslessPreset(&cfg, level)) return -1;
    cfg.exact = 1; // keep RGB under transparent pixels: truly lossless
  } else {
    if (!WebPConfigPreset(&cfg, WEBP_PRESET_DEFAULT, quality)) return -1;
    cfg.method = 6;
  }
  cfg.thread_level = 1;
  WebPPicture pic;
  if (!WebPPictureInit(&pic)) return -1;
  pic.use_argb = 1;
  pic.width = w;
  pic.height = h;
  WebPMemoryWriter wr;
  WebPMemoryWriterInit(&wr);
  pic.writer = WebPMemoryWrite;
  pic.custom_ptr = &wr;
  int ok = WebPPictureImportRGBA(&pic, rgba, stride) && WebPEncode(&cfg, &pic);
  WebPPictureFree(&pic);
  if (!ok) {
    WebPMemoryWriterClear(&wr);
    return -1;
  }
  if (!iccLen && !exifLen && !xmpLen) {
    *out = wr.mem; // WebPMemoryWriter allocates with malloc
    *outLen = wr.size;
    return 0;
  }
  int rc = -1;
  WebPMux *mux = WebPMuxNew();
  WebPData img = {wr.mem, wr.size}, asm_ = {NULL, 0};
  if (mux && WebPMuxSetImage(mux, &img, 1) == WEBP_MUX_OK) {
    WebPData c;
    int good = 1;
    if (iccLen) { c.bytes = icc; c.size = iccLen; good &= WebPMuxSetChunk(mux, "ICCP", &c, 1) == WEBP_MUX_OK; }
    if (exifLen) { c.bytes = exif; c.size = exifLen; good &= WebPMuxSetChunk(mux, "EXIF", &c, 1) == WEBP_MUX_OK; }
    if (xmpLen) { c.bytes = xmp; c.size = xmpLen; good &= WebPMuxSetChunk(mux, "XMP ", &c, 1) == WEBP_MUX_OK; }
    if (good && WebPMuxAssemble(mux, &asm_) == WEBP_MUX_OK) {
      *out = malloc(asm_.size);
      if (*out) {
        memcpy(*out, asm_.bytes, asm_.size);
        *outLen = asm_.size;
        rc = 0;
      }
      WebPDataClear(&asm_);
    }
  }
  if (mux) WebPMuxDelete(mux);
  WebPMemoryWriterClear(&wr);
  return rc;
}
