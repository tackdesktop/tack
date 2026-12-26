// quick_darwin.m's C interface (cgo).

#pragma once

void clack_quick_status(const char *label, const char *tip, const char *spec);
void clack_quick_hide(void);
void clack_quick_dock(const char *spec);
char *clack_quick_dump(const char *spec); // main thread only (tests)
