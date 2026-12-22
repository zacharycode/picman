// picman_jpegli: JPEG encoding for Picman, built on Google's jpegli (statically
// linked). Quality is a butteraugli distance: 1.0 is "visually lossless", and
// adaptive quantisation spends bits where the eye notices. Used to export
// JPEG XL / lossy images as JPEG for sharing.
#include <setjmp.h>
#include <stdio.h>
#include <stdlib.h>
#include <string.h>
#include "jpegli/encode.h"

#define EXPORT extern "C" __attribute__((visibility("default")))

struct err_mgr {
  struct jpeg_error_mgr pub;
  jmp_buf jump;
};
static void on_error(j_common_ptr c) { longjmp(((struct err_mgr *)c->err)->jump, 1); }
static void on_message(j_common_ptr c) { (void)c; }

EXPORT void picman_jpegli_free(void *p) { free(p); }

// picman_jpegli_encode encodes the RGB of RGBA8 pixels (alpha ignored; the
// caller flattens). icc/exif (TIFF block)/xmp are written as APP markers.
EXPORT int picman_jpegli_encode(const unsigned char *rgba, int w, int h, int stride, float distance, int progressive,
                                const unsigned char *icc, size_t iccLen, const unsigned char *exif, size_t exifLen,
                                const unsigned char *xmp, size_t xmpLen, unsigned char **out, unsigned long *outLen) {
  struct jpeg_compress_struct cinfo;
  struct err_mgr jerr;
  unsigned char *buf = NULL, *row = NULL, *marker = NULL;
  unsigned long len = 0;
  *out = NULL;
  *outLen = 0;
  cinfo.err = jpegli_std_error(&jerr.pub);
  jerr.pub.error_exit = on_error;
  jerr.pub.output_message = on_message;
  if (setjmp(jerr.jump)) {
    jpegli_destroy_compress(&cinfo);
    free(buf);
    free(row);
    free(marker);
    return -1;
  }
  jpegli_CreateCompress(&cinfo, JPEG_LIB_VERSION, sizeof(cinfo));
  jpegli_mem_dest(&cinfo, &buf, &len);
  cinfo.image_width = (JDIMENSION)w;
  cinfo.image_height = (JDIMENSION)h;
  cinfo.input_components = 3;
  cinfo.in_color_space = JCS_RGB;
  jpegli_set_defaults(&cinfo);
  jpegli_set_distance(&cinfo, distance, TRUE);
  jpegli_set_progressive_level(&cinfo, progressive ? 2 : 0);
  jpegli_start_compress(&cinfo, TRUE);
  if (exifLen) {
    marker = (unsigned char *)malloc(exifLen + 6);
    memcpy(marker, "Exif\0\0", 6);
    memcpy(marker + 6, exif, exifLen);
    if (exifLen + 6 <= 65533) jpegli_write_marker(&cinfo, JPEG_APP0 + 1, marker, (unsigned int)(exifLen + 6));
    free(marker);
    marker = NULL;
  }
  if (xmpLen) {
    static const char ns[] = "http://ns.adobe.com/xap/1.0/";
    size_t nsLen = sizeof(ns); // includes the NUL separator
    marker = (unsigned char *)malloc(nsLen + xmpLen);
    memcpy(marker, ns, nsLen);
    memcpy(marker + nsLen, xmp, xmpLen);
    if (nsLen + xmpLen <= 65533) jpegli_write_marker(&cinfo, JPEG_APP0 + 1, marker, (unsigned int)(nsLen + xmpLen));
    free(marker);
    marker = NULL;
  }
  if (iccLen) jpegli_write_icc_profile(&cinfo, icc, (unsigned int)iccLen);
  row = (unsigned char *)malloc((size_t)w * 3);
  while (cinfo.next_scanline < cinfo.image_height) {
    const unsigned char *s = rgba + (size_t)cinfo.next_scanline * (size_t)stride;
    for (int x = 0; x < w; x++) {
      row[3 * x] = s[4 * x];
      row[3 * x + 1] = s[4 * x + 1];
      row[3 * x + 2] = s[4 * x + 2];
    }
    JSAMPROW r = row;
    jpegli_write_scanlines(&cinfo, &r, 1);
  }
  jpegli_finish_compress(&cinfo);
  jpegli_destroy_compress(&cinfo);
  free(row);
  *out = buf;
  *outLen = len;
  return 0;
}
