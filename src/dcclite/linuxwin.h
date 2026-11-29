//go:build linux && native && cgo

#ifndef DCC_LINUXWIN_H
#define DCC_LINUXWIN_H

typedef struct { int x, y, w, h, max; } dcc_geom;

int dcc_gtk_run(const char *url, const char *origin, const char *datadir, const char *title, const dcc_geom *init);
void dcc_gtk_geom(dcc_geom *out);

void dcc_gtk_quit(void);
void dcc_gtk_box(int x, int y, int w, int h, int show);
void dcc_gtk_fullscreen(int on);
void dcc_gtk_cursor(int hide);
void dcc_gtk_ping(void);

// Plain reads, safe from any thread.
unsigned long dcc_gtk_video_xid(void);
void dcc_gtk_view_size(int *w, int *h);

#endif
