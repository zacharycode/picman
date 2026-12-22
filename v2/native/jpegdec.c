// picman_jpegdec: JPEG decoding for Picman's thumbnail pack, built on
// libjpeg-turbo 3 (statically linked; see scripts/build-codecs.sh).
//
// The thumbnails Picman writes are opaque sRGB JPEGs, so they need no colour
// management: libjpeg-turbo's SIMD decoder turns them straight into RGBA,
// several times faster than ImageIO. DCT scaling (n/8) gives a reduced-size
// decode for free when the grid wants fewer pixels than the thumbnail has.
#include <stddef.h>
#include <stdint.h>
#include <turbojpeg.h>

#define EXPORT __attribute__((visibility("default")))

// Picks the smallest n/8 scale whose result still covers maxPx on the long
// edge (maxPx <= 0: full size).
static tjscalingfactor pick_scale(int w, int h, int maxPx) {
  tjscalingfactor sf = {1, 1};
  if (maxPx <= 0) return sf;
  int longEdge = w > h ? w : h;
  for (int n = 1; n < 8; n++) {
    if ((longEdge * n + 7) / 8 >= maxPx) {
      // libjpeg-turbo only accepts reduced fractions (1/4, not 2/8).
      int d = 8, a = n, b = 8;
      while (b) { int t = a % b; a = b; b = t; }
      sf.num = n / a;
      sf.denom = d / a;
      return sf;
    }
  }
  return sf;
}

// picman_jpeg_size reports the size picman_jpeg_decode will produce for
// maxPx. Returns 0 on success.
EXPORT int picman_jpeg_size(const unsigned char *buf, size_t len, int maxPx, int *outW, int *outH) {
  tjhandle h = tj3Init(TJINIT_DECOMPRESS);
  if (!h) return -1;
  int rc = -1;
  if (tj3DecompressHeader(h, buf, len) == 0) {
    int w = tj3Get(h, TJPARAM_JPEGWIDTH), hh = tj3Get(h, TJPARAM_JPEGHEIGHT);
    int cs = tj3Get(h, TJPARAM_COLORSPACE);
    // CMYK/YCCK need ImageIO's colour management.
    if (w > 0 && hh > 0 && cs != TJCS_CMYK && cs != TJCS_YCCK) {
      tjscalingfactor sf = pick_scale(w, hh, maxPx);
      *outW = TJSCALED(w, sf);
      *outH = TJSCALED(hh, sf);
      rc = 0;
    }
  }
  tj3Destroy(h);
  return rc;
}

// picman_jpeg_decode decodes into dst (RGBA, opaque) at the size
// picman_jpeg_size reported for the same maxPx. Returns 0 on success.
EXPORT int picman_jpeg_decode(const unsigned char *buf, size_t len, int maxPx, unsigned char *dst, int pitch) {
  tjhandle h = tj3Init(TJINIT_DECOMPRESS);
  if (!h) return -1;
  int rc = -1;
  tj3Set(h, TJPARAM_STOPONWARNING, 0);
  tj3Set(h, TJPARAM_MAXPIXELS, 100000000);
  if (tj3DecompressHeader(h, buf, len) == 0) {
    int w = tj3Get(h, TJPARAM_JPEGWIDTH), hh = tj3Get(h, TJPARAM_JPEGHEIGHT);
    tjscalingfactor sf = pick_scale(w, hh, maxPx);
    if (tj3SetScalingFactor(h, sf) == 0 && tj3Decompress8(h, buf, len, dst, pitch, TJPF_RGBA) == 0) rc = 0;
  }
  tj3Destroy(h);
  return rc;
}

// picman_jpeg_icc returns the embedded ICC profile (0 with *outLen = 0 when
// there is none). The buffer is released with picman_jpeg_free.
EXPORT int picman_jpeg_icc(const unsigned char *buf, size_t len, unsigned char **out, size_t *outLen) {
  *out = NULL;
  *outLen = 0;
  tjhandle h = tj3Init(TJINIT_DECOMPRESS);
  if (!h) return -1;
  int rc = -1;
  if (tj3DecompressHeader(h, buf, len) == 0) {
    rc = 0;
    if (tj3GetICCProfile(h, out, outLen) != 0) {
      *out = NULL;
      *outLen = 0;
    }
  }
  tj3Destroy(h);
  return rc;
}

EXPORT void picman_jpeg_free(void *p) { tj3Free(p); }
