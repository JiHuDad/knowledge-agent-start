---
id: TST-PUMP-001
kind: test
title: 펌프 압력 기준 점검
verification_status: unverified_candidate
basis: fact
evidence:
  - {source: docs, path: 점검 안내서.md, sha256: 158624ec784e489a9792a47c053eaceb47eb00683384e832e26cc91c728264ce, loc: "L19-L19/c[2]", quote: "10 bar"}
  - {source: docs, path: 설비 점검표.xlsx, sha256: 64619c63e93777319517e3e30ec891209489a3799b52ad4280210e9f5313fdae, loc: "sheet[점검]/A2", quote: "펌프 압력"}
links:
  - {type: verifies, to: REQ-PUMP-001}
---
점검 안내서의 압력 기준(10 bar)과 설비 점검표의 펌프 압력 항목으로 과압 정지 요구사항을 검증한다.
