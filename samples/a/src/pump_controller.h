#ifndef SAMPLE_PUMP_CONTROLLER_H
#define SAMPLE_PUMP_CONTROLLER_H

#include <string>

namespace sample {
namespace pump {

// 기본 과압 임계치 상수
constexpr double kDefaultPressureLimitBar = 10.0;

// 가상 펌프 제어기 클래스
class PumpController {
public:
    PumpController();
    void checkPressure(double bar);
    void checkPressure(double bar, bool emergency);
    void stop();
    void flushLog();
    bool isRunning() const;

private:
    bool running_;
    std::string last_message_;
};

}  // namespace pump
}  // namespace sample

#endif  // SAMPLE_PUMP_CONTROLLER_H
