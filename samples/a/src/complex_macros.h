#ifndef SAMPLE_COMPLEX_MACROS_H
#define SAMPLE_COMPLEX_MACROS_H

#define BEGIN_PUMP_BLOCK(name) void name() {
#define END_PUMP_BLOCK }

#if defined(SAMPLE_USE_ALT_BRANCH)
BEGIN_PUMP_BLOCK(altReset)
    int state = 1;
#else
BEGIN_PUMP_BLOCK(defaultReset)
    int state = 0;
#endif
END_PUMP_BLOCK

#endif  // SAMPLE_COMPLEX_MACROS_H
