#include "pump_controller.h"

namespace sample {
namespace pump {

PumpController::PumpController() : running_(true), last_message_("") {}

// REQ-PUMP-007
void PumpController::checkPressure(double bar) {
    // 중괄호 { } 가 주석에 포함되어도 함수 경계가 깨지지 않아야 한다
    if (bar > 12) {
        last_message_ = "overpressure {stop}";
        stop();
    }
}

void PumpController::checkPressure(double bar, bool emergency) {
    if (emergency || bar > 12) {
        last_message_ = R"(emergency {stop} triggered)";
        stop();
    }
}

void PumpController::stop() {
    running_ = false;
}

// REQ-PUMP-999
void PumpController::flushLog() {
    last_message_.clear();
}

bool PumpController::isRunning() const {
    return running_;
}

}  // namespace pump
}  // namespace sample
