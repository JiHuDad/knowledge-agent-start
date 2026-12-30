package isolation

import "runtime/debug"

// Enforced는 이 운영체제에서 메모리·CPU 상한을 OS가 강제하는지다.
const Enforced = enforced

// Notice는 보고서에 적는 이 운영체제의 격리 수준이다.
func Notice() string {
	return "문서마다 별도 작업자 프로세스에서 읽는다. " + notice
}

// Apply는 현재 프로세스에 상한을 건다. 작업자가 원본을 읽기 전에 부른다.
// OS 상한을 걸지 못하면 error를 내며, 호출자는 읽지 않고 끝내야 한다.
func Apply(l Limits) error {
	if l.MemoryBytes > 0 {
		soft := l.MemoryBytes
		if enforced {
			soft -= soft / 10 // 하드 상한에 닿기 전에 GC가 먼저 회수하게 한다.
		}
		debug.SetMemoryLimit(soft)
	}
	return applyOS(l)
}
