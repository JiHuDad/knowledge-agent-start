package check

import (
	"encoding/json"
	"os"
	"testing"

	"kl/internal/model"
)

// T145의 수기 정답은 Ref와 Gap.Sources를 생략한다. 부품의 경로와
// 동명 형제 번호만 보충하고 읽기 코드 없이 실제 사본을 대사한다.
func TestAnswers(t *testing.T) {
	for _, name := range []string{"정상", "복합"} {
		t.Run(name, func(t *testing.T) {
			base := "../testdata/" + name + " 발표"
			raw, err := os.ReadFile(base + ".json")
			if err != nil {
				t.Fatal(err)
			}
			var d model.Document
			if err := json.Unmarshal(raw, &d); err != nil {
				t.Fatal(err)
			}
			d.Ref = model.SourceRef{Source: "docs", Path: name + " 발표.pptx"}
			if name == "복합" {
				const tree = "ppt/slides/slide1.xml#/p:sld[1]/p:cSld[1]/p:spTree[1]/"
				for i, element := range []string{
					"p:pic[1]",
					"p:graphicFrame[1]/a:graphic[1]/a:graphicData[1]/c:chart[1]",
					"p:graphicFrame[2]/a:graphic[1]/a:graphicData[1]/dgm:relIds[1]",
					"p:sp[2]/p:txBody[1]/a:p[1]/a:r[1]/a:rPr[1]/a:hlinkClick[1]",
				} {
					d.Gaps[i].Sources = []string{tree + element}
				}
			}
			saved, err := json.Marshal(d)
			if err != nil {
				t.Fatal(err)
			}
			if err := Verify(t.Context(), d.Ref, base+".pptx", saved, Limits{}); err != nil {
				t.Fatal(err)
			}
		})
	}
}
