#include "pump_controller.h"

#include <cassert>

namespace sample {
namespace pump {

// REQ-PUMP-007
void testOverpressureStopsPump() {
    PumpController controller;
    controller.checkPressure(12.5);
    assert(!controller.isRunning());
}

void testNormalPressureKeepsPumpRunning() {
    PumpController controller;
    controller.checkPressure(8.0);
    assert(controller.isRunning());
}

}  // namespace pump
}  // namespace sample
