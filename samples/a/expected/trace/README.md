# trace 단계에서 재검토

이 디렉터리의 파일은 T163 이전의 다문서 연결·불일치 기대치 원본을 수정 없이 보존한 것이다.
단일 문서 근거 기준의 추출 항목은 `samples/a/expected/items/`에서 관리하며, 아래 파일들은 **trace 단계에서 재검토**한다.

- `DES-PUMP-001.md`: `REQ-PUMP-001`과의 `satisfies` 연결 포함 원본
- `REQ-PUMP-001.md`: `REQ-PUMP-001`(과압 감지 시 펌프 정지)과 `REQ-PUMP-007`(정지 조건: 압력 10 bar 초과)의 연결 후보
- `REQ-VALVE-001.md`: `정비 절차서.docx`와 `펌프 운전 절차.xhtml` 2개 문서를 묶은 원본
- `TST-PUMP-001.md`: `점검 안내서.md`와 `설비 점검표.xlsx` 2개 문서를 묶고 `verifies` 연결을 포함한 원본
- `mismatches.yaml`: `MIS-001`, `MIS-002` 문서 간 불일치 목록 원본
