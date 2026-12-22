// picman_jxl: JPEG XL for Picman, built on libjxl (statically linked; see
// scripts/build-deps.sh and scripts/build-codecs.sh).
//
//   picman_jxl_info / picman_jxl_decode   display and thumbnails (any macOS)
//   picman_jxl_encode                     lossy (distance) or lossless
//   picman_jxl_transcode_jpeg             lossless JPEG -> JXL (-20% typ.)
//   picman_jxl_reconstruct_jpeg           JXL -> the original JPEG, bit-exact
//
// Every function returns 0 on success; buffers it allocates are released with
// picman_jxl_free.
#include <jxl/cms.h>
#include <jxl/color_encoding.h>
#include <jxl/decode.h>
#include <jxl/encode.h>
#include <jxl/thread_parallel_runner.h>
#include <stdint.h>
#include <stdlib.h>
#include <string.h>

#define EXPORT __attribute__((visibility("default")))

EXPORT void picman_jxl_free(void *p) { free(p); }

static void *make_runner(int threads) {
  return threads > 1 ? JxlThreadParallelRunnerCreate(NULL, (size_t)threads) : NULL;
}

// picman_jxl_info reports the displayed size (orientation applied) and
// whether the image has alpha.
EXPORT int picman_jxl_info(const uint8_t *buf, size_t n, int *w, int *h, int *alpha) {
  JxlDecoder *d = JxlDecoderCreate(NULL);
  if (!d) return -1;
  int rc = -1;
  JxlDecoderSubscribeEvents(d, JXL_DEC_BASIC_INFO);
  JxlDecoderSetInput(d, buf, n);
  JxlDecoderCloseInput(d);
  if (JxlDecoderProcessInput(d) == JXL_DEC_BASIC_INFO) {
    JxlBasicInfo bi;
    if (JxlDecoderGetBasicInfo(d, &bi) == JXL_DEC_SUCCESS) {
      int swap = bi.orientation > 4;
      *w = (int)(swap ? bi.ysize : bi.xsize);
      *h = (int)(swap ? bi.xsize : bi.ysize);
      *alpha = bi.alpha_bits > 0;
      rc = 0;
    }
  }
  JxlDecoderDestroy(d);
  return rc;
}

// picman_jxl_decode decodes the first frame into dst (RGBA8, rows of pitch
// bytes, orientation applied). to_srgb converts to sRGB (what Picman draws);
// otherwise pixels stay in the image's own colour space, whose ICC profile is
// returned in *icc (may be NULL). premul premultiplies alpha.
EXPORT int picman_jxl_decode(const uint8_t *buf, size_t n, int to_srgb, int premul, int threads,
                             uint8_t *dst, size_t dstLen, uint8_t **icc, size_t *iccLen) {
  if (icc) {
    *icc = NULL;
    *iccLen = 0;
  }
  JxlDecoder *d = JxlDecoderCreate(NULL);
  if (!d) return -1;
  void *runner = make_runner(threads);
  if (runner) JxlDecoderSetParallelRunner(d, JxlThreadParallelRunner, runner);
  JxlDecoderSetCms(d, *JxlGetDefaultCms());
  JxlDecoderSubscribeEvents(d, JXL_DEC_BASIC_INFO | JXL_DEC_COLOR_ENCODING | JXL_DEC_FULL_IMAGE);
  JxlDecoderSetInput(d, buf, n);
  JxlDecoderCloseInput(d);
  JxlPixelFormat fmt = {4, JXL_TYPE_UINT8, JXL_NATIVE_ENDIAN, 0};
  int rc = -1, hasAlpha = 0;
  for (;;) {
    JxlDecoderStatus s = JxlDecoderProcessInput(d);
    if (s == JXL_DEC_BASIC_INFO) {
      JxlBasicInfo bi;
      if (JxlDecoderGetBasicInfo(d, &bi) != JXL_DEC_SUCCESS) break;
      hasAlpha = bi.alpha_bits > 0;
      continue;
    }
    if (s == JXL_DEC_COLOR_ENCODING) {
      if (to_srgb) {
        JxlColorEncoding ce;
        JxlColorEncodingSetToSRGB(&ce, JXL_FALSE);
        if (JxlDecoderSetOutputColorProfile(d, &ce, NULL, 0) != JXL_DEC_SUCCESS) break;
      } else {
        // Output in the original colour space (XYB images need the CMS).
        size_t sz = 0;
        if (JxlDecoderGetICCProfileSize(d, JXL_COLOR_PROFILE_TARGET_ORIGINAL, &sz) == JXL_DEC_SUCCESS && sz > 0) {
          uint8_t *p = malloc(sz);
          if (!p || JxlDecoderGetColorAsICCProfile(d, JXL_COLOR_PROFILE_TARGET_ORIGINAL, p, sz) != JXL_DEC_SUCCESS ||
              JxlDecoderSetOutputColorProfile(d, NULL, p, sz) != JXL_DEC_SUCCESS) {
            free(p);
            break;
          }
          if (icc) {
            *icc = p;
            *iccLen = sz;
          } else {
            free(p);
          }
        }
      }
      continue;
    }
    if (s == JXL_DEC_NEED_IMAGE_OUT_BUFFER) {
      size_t sz = 0;
      if (JxlDecoderImageOutBufferSize(d, &fmt, &sz) != JXL_DEC_SUCCESS || sz != dstLen) break;
      if (JxlDecoderSetImageOutBuffer(d, &fmt, dst, sz) != JXL_DEC_SUCCESS) break;
      continue;
    }
    if (s == JXL_DEC_FULL_IMAGE) {
      rc = 0; // first frame is enough
      break;
    }
    break; // error, or success without an image
  }
  if (rc == 0 && premul && hasAlpha) {
    for (size_t i = 0; i + 3 < dstLen; i += 4) {
      unsigned a = dst[i + 3];
      if (a == 255) continue;
      dst[i] = (uint8_t)((dst[i] * a + 127) / 255);
      dst[i + 1] = (uint8_t)((dst[i + 1] * a + 127) / 255);
      dst[i + 2] = (uint8_t)((dst[i + 2] * a + 127) / 255);
    }
  }
  if (rc != 0 && icc && *icc) {
    free(*icc);
    *icc = NULL;
    *iccLen = 0;
  }
  if (runner) JxlThreadParallelRunnerDestroy(runner);
  JxlDecoderDestroy(d);
  return rc;
}

static int drain(JxlEncoder *enc, uint8_t **out, size_t *outLen) {
  size_t cap = 1 << 16, used = 0;
  uint8_t *buf = malloc(cap);
  if (!buf) return -1;
  for (;;) {
    uint8_t *next = buf + used;
    size_t avail = cap - used;
    JxlEncoderStatus s = JxlEncoderProcessOutput(enc, &next, &avail);
    used = (size_t)(next - buf);
    if (s == JXL_ENC_SUCCESS) break;
    if (s != JXL_ENC_NEED_MORE_OUTPUT) {
      free(buf);
      return -1;
    }
    cap *= 2;
    uint8_t *nb = realloc(buf, cap);
    if (!nb) {
      free(buf);
      return -1;
    }
    buf = nb;
  }
  *out = buf;
  *outLen = used;
  return 0;
}

// picman_jxl_encode encodes non-premultiplied RGBA8 pixels (rows of stride
// bytes) in the colour space of icc (sRGB when iccLen is 0). distance 0 means
// lossless; 1.0 is "visually lossless". orientation (1-8) is the EXIF value
// the stored pixels need; exif is a TIFF block, xmp an XMP packet (optional).
EXPORT int picman_jxl_encode(const uint8_t *px, int w, int h, int stride, int alpha, const uint8_t *icc,
                             size_t iccLen, float distance, int effort, int orientation, const uint8_t *exif,
                             size_t exifLen, const uint8_t *xmp, size_t xmpLen, int threads, uint8_t **out,
                             size_t *outLen) {
  *out = NULL;
  *outLen = 0;
  int ch = alpha ? 4 : 3;
  size_t rowBytes = (size_t)w * (size_t)ch;
  uint8_t *packed = malloc(rowBytes * (size_t)h);
  if (!packed) return -1;
  for (int y = 0; y < h; y++) {
    const uint8_t *s = px + (size_t)y * (size_t)stride;
    uint8_t *t = packed + (size_t)y * rowBytes;
    if (alpha) {
      memcpy(t, s, rowBytes);
    } else {
      for (int x = 0; x < w; x++) {
        t[3 * x] = s[4 * x];
        t[3 * x + 1] = s[4 * x + 1];
        t[3 * x + 2] = s[4 * x + 2];
      }
    }
  }
  JxlEncoder *enc = JxlEncoderCreate(NULL);
  void *runner = make_runner(threads);
  int rc = -1;
  if (!enc) goto done;
  if (runner) JxlEncoderSetParallelRunner(enc, JxlThreadParallelRunner, runner);
  if (exifLen || xmpLen) JxlEncoderUseBoxes(enc);
  JxlBasicInfo bi;
  JxlEncoderInitBasicInfo(&bi);
  bi.xsize = (uint32_t)w;
  bi.ysize = (uint32_t)h;
  bi.bits_per_sample = 8;
  bi.num_color_channels = 3;
  if (alpha) {
    bi.alpha_bits = 8;
    bi.num_extra_channels = 1;
  }
  bi.uses_original_profile = distance == 0 ? JXL_TRUE : JXL_FALSE;
  bi.orientation = (orientation >= 1 && orientation <= 8) ? (JxlOrientation)orientation : JXL_ORIENT_IDENTITY;
  if (JxlEncoderSetBasicInfo(enc, &bi) != JXL_ENC_SUCCESS) goto done;
  if (iccLen) {
    if (JxlEncoderSetICCProfile(enc, icc, iccLen) != JXL_ENC_SUCCESS) goto done;
  } else {
    JxlColorEncoding ce;
    JxlColorEncodingSetToSRGB(&ce, JXL_FALSE);
    if (JxlEncoderSetColorEncoding(enc, &ce) != JXL_ENC_SUCCESS) goto done;
  }
  if (exifLen) {
    // The Exif box starts with a 4-byte offset to the TIFF header.
    uint8_t *box = calloc(1, exifLen + 4);
    if (!box) goto done;
    memcpy(box + 4, exif, exifLen);
    JxlEncoderStatus s = JxlEncoderAddBox(enc, "Exif", box, exifLen + 4, JXL_FALSE);
    free(box);
    if (s != JXL_ENC_SUCCESS) goto done;
  }
  if (xmpLen && JxlEncoderAddBox(enc, "xml ", xmp, xmpLen, JXL_FALSE) != JXL_ENC_SUCCESS) goto done;
  if (exifLen || xmpLen) JxlEncoderCloseBoxes(enc);
  JxlEncoderFrameSettings *fs = JxlEncoderFrameSettingsCreate(enc, NULL);
  if (distance == 0) {
    if (JxlEncoderSetFrameLossless(fs, JXL_TRUE) != JXL_ENC_SUCCESS) goto done;
  } else if (JxlEncoderSetFrameDistance(fs, distance) != JXL_ENC_SUCCESS) {
    goto done;
  }
  JxlEncoderFrameSettingsSetOption(fs, JXL_ENC_FRAME_SETTING_EFFORT, effort);
  JxlPixelFormat fmt = {(uint32_t)ch, JXL_TYPE_UINT8, JXL_NATIVE_ENDIAN, 0};
  if (JxlEncoderAddImageFrame(fs, &fmt, packed, rowBytes * (size_t)h) != JXL_ENC_SUCCESS) goto done;
  JxlEncoderCloseInput(enc);
  rc = drain(enc, out, outLen);
done:
  free(packed);
  if (enc) JxlEncoderDestroy(enc);
  if (runner) JxlThreadParallelRunnerDestroy(runner);
  return rc;
}

// picman_jxl_transcode_jpeg recompresses a JPEG losslessly; the result keeps
// the data needed to rebuild the original file byte for byte (and its
// EXIF/XMP/ICC).
EXPORT int picman_jxl_transcode_jpeg(const uint8_t *jpeg, size_t n, int effort, int threads, uint8_t **out,
                                     size_t *outLen) {
  *out = NULL;
  *outLen = 0;
  JxlEncoder *enc = JxlEncoderCreate(NULL);
  if (!enc) return -1;
  void *runner = make_runner(threads);
  if (runner) JxlEncoderSetParallelRunner(enc, JxlThreadParallelRunner, runner);
  int rc = -1;
  JxlEncoderUseContainer(enc, JXL_TRUE);
  if (JxlEncoderStoreJPEGMetadata(enc, JXL_TRUE) == JXL_ENC_SUCCESS) {
    JxlEncoderFrameSettings *fs = JxlEncoderFrameSettingsCreate(enc, NULL);
    JxlEncoderFrameSettingsSetOption(fs, JXL_ENC_FRAME_SETTING_EFFORT, effort);
    if (JxlEncoderAddJPEGFrame(fs, jpeg, n) == JXL_ENC_SUCCESS) {
      JxlEncoderCloseInput(enc);
      rc = drain(enc, out, outLen);
    }
  }
  if (runner) JxlThreadParallelRunnerDestroy(runner);
  JxlEncoderDestroy(enc);
  return rc;
}

// picman_jxl_reconstruct_jpeg rebuilds the original JPEG from a JXL made by
// picman_jxl_transcode_jpeg. Returns -2 when the file holds no JPEG data.
EXPORT int picman_jxl_reconstruct_jpeg(const uint8_t *buf, size_t n, uint8_t **out, size_t *outLen) {
  *out = NULL;
  *outLen = 0;
  JxlDecoder *d = JxlDecoderCreate(NULL);
  if (!d) return -1;
  JxlDecoderSubscribeEvents(d, JXL_DEC_JPEG_RECONSTRUCTION | JXL_DEC_FULL_IMAGE);
  JxlDecoderSetInput(d, buf, n);
  JxlDecoderCloseInput(d);
  size_t cap = n + (n >> 1) + 4096, used = 0;
  uint8_t *jpg = NULL;
  int rc = -1, started = 0;
  for (;;) {
    JxlDecoderStatus s = JxlDecoderProcessInput(d);
    if (s == JXL_DEC_JPEG_RECONSTRUCTION) {
      jpg = malloc(cap);
      if (!jpg || JxlDecoderSetJPEGBuffer(d, jpg, cap) != JXL_DEC_SUCCESS) break;
      started = 1;
      continue;
    }
    if (s == JXL_DEC_JPEG_NEED_MORE_OUTPUT) {
      used = cap - JxlDecoderReleaseJPEGBuffer(d);
      cap *= 2;
      uint8_t *nb = realloc(jpg, cap);
      if (!nb) break;
      jpg = nb;
      if (JxlDecoderSetJPEGBuffer(d, jpg + used, cap - used) != JXL_DEC_SUCCESS) break;
      continue;
    }
    if (s == JXL_DEC_FULL_IMAGE && started) {
      size_t left = JxlDecoderReleaseJPEGBuffer(d);
      *outLen = cap - left;
      *out = jpg;
      jpg = NULL;
      rc = 0;
      break;
    }
    if (s == JXL_DEC_NEED_IMAGE_OUT_BUFFER || (s == JXL_DEC_FULL_IMAGE && !started)) rc = -2;
    break;
  }
  free(jpg);
  JxlDecoderDestroy(d);
  return rc;
}
