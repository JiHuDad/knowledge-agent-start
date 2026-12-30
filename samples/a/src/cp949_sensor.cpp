// 압력 센서 보정 모듈 (CP949 인코딩 견본)
namespace sample {

// 기본 센서 오프셋 상수
constexpr double kSensorOffsetBar = 0.25;

// 센서 원시값을 bar 단위로 변환한다
double readPressureBar(int raw) {
    return (static_cast<double>(raw) * 0.01) - kSensorOffsetBar;
}

}  // namespace sample
