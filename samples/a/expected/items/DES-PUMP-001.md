---
id: DES-PUMP-001
kind: design
title: 과압 시 펌프 정지 제어 로직
verification_status: unverified_candidate
basis: hypothesis
evidence:
  - {source: wiki, path: 펌프 운전 절차.xhtml, sha256: 068683df4cadc0e4287d1b6cb2ecb5791f72d366798dc271544ce5cee983fbaa, loc: "body/macro[3]/p[1]", quote: "if (p > 10) {\n    stop();\n}"}
links: []
---
`p`가 10을 초과하면 `stop()`을 호출하는 제어 로직이다.
