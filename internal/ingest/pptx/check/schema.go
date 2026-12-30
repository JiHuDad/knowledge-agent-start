package check

import (
	"encoding/xml"
	"strings"
)

// 원본 ID에 쓰이는 이름. XML에 쓰인 접두어 대신 URI로 구분한다.
const office = "http://schemas.openxmlformats.org/"
const strict = "http://purl.oclc.org/ooxml/"
const ms = "http://schemas.microsoft.com/office/"

var aliases = map[string]string{
	office + "package/2006/content-types": "", "http://schemas.openxmlformats.org/package/2006/relationships": "",
	office + "presentationml/2006/main": "p", strict + "presentationml/main": "p",
	office + "drawingml/2006/main": "a", strict + "drawingml/main": "a",
	office + "drawingml/2006/chart": "c", strict + "drawingml/chart": "c",
	office + "drawingml/2006/diagram": "dgm", strict + "drawingml/diagram": "dgm",
	office + "officeDocument/2006/relationships": "r", strict + "officeDocument/relationships": "r",
	office + "officeDocument/2006/math": "m", strict + "officeDocument/math": "m",
	office + "markup-compatibility/2006": "mc", "http://www.w3.org/XML/1998/namespace": "xml",
	"urn:schemas-microsoft-com:office:office": "o", "urn:schemas-microsoft-com:vml": "v",
	ms + "powerpoint/2010/main": "p14", ms + "powerpoint/2012/main": "p15",
	ms + "powerpoint/2018/8/main": "p188", ms + "powerpoint/2018/8/animation": "p188anim",
	ms + "drawing/2010/main": "a14", ms + "drawing/2014/main": "a16", ms + "drawing/2016/SVG/main": "asvg",
}

func qname(n xml.Name) string {
	prefix, ok := aliases[n.Space]
	if !ok {
		prefix = n.Space
	}
	if prefix == "" {
		return n.Local
	}
	return prefix + ":" + n.Local
}

func declaration(_, key string) bool { return key == "xmlns" || strings.HasPrefix(key, "xmlns:") }

type names map[string]bool

func words(s string) names {
	m := names{}
	for _, w := range strings.Fields(s) {
		m[w] = true
	}
	return m
}

type category int

const (
	unknown category = iota
	content
	style
	effect
)

type rule struct {
	class category
	keys  names
}

// 요소별 허용 속성과 처리 종류를 함께 정의한다.
var schema = func() map[string]rule {
	m := map[string]rule{}
	register := func(prefix, list string, c category, attrs string) {
		keys := words(attrs)
		for _, tag := range strings.Fields(list) {
			m[prefix+tag] = rule{c, keys}
		}
	}
	add := func(tags, attrs string) { register("", tags, content, attrs) }
	add("p:presentation", "conformance serverZoom firstSlideNum showSpecialPlsOnTitleSld rtl removePersonalInfoOnSave compatMode strictFirstAndLastChars embedTrueTypeFonts saveSubsetFonts autoCompressPictures bookmarkIdSeed")
	add("p:sld", "showMasterSp showMasterPhAnim show")
	add("p:sldLayout", "preserve matchingName type userDrawn showMasterSp showMasterPhAnim")
	add("p:notes", "showMasterSp showMasterPhAnim")
	add("p:sldMaster", "preserve")
	add("p:sldId", "r:id id")
	add("p:cSld", "name")
	add("p:sldIdLst p:spTree p:txBody p:cm p:cmLst p:embed", "")
	add("p:graphicFrame p:pic p:sp p:cxnSp p:grpSp", "bwMode useBgFill")
	add("p:nvPicPr p:nvSpPr p:nvCxnSpPr p:nvGrpSpPr p:nvGraphicFramePr p:cNvGrpSpPr p:cNvCxnSpPr p:cNvGraphicFramePr", "")
	add("p:cNvPr", "hidden id name title descr")
	add("p:nvPr", "userDrawn isPhoto")
	add("p:cNvSpPr", "txBox")
	add("p:cNvPicPr", "preferRelativeResize")
	add("p:ph", "idx type hasCustomPrompt sz orient")
	add("p:oleObj", "r:id progId spid name imgW imgH showAsIcon")
	add("p:link", "updateAutomatic")
	add("p:audio p:video p:snd p14:media a:quickTimeFile a:audioFile a:wavAudioFile a:videoFile a:snd", "name contentType builtIn r:id r:link r:embed")
	add("a:txBody a:r a:p a:t a:br a:graphic a:tbl m:oMath m:oMathPara a14:m mc:AlternateContent mc:Fallback", "")
	add("mc:Choice", "Requires")
	add("a:fld", "type id")
	add("a:tr", "h")
	add("a:tc", "id gridSpan rowSpan vMerge hMerge")
	add("a:graphicData", "uri")
	add("a:blip asvg:svgBlip", "cstate r:link r:embed")
	add("p:blipFill a:blipFill", "rotWithShape dpi")
	add("a:hlinkMouseOver a:hlinkHover a:hlinkClick", "action tooltip history r:id endSnd highlightClick tgtFrame invalidUrl")
	add("c:chart", "r:id")
	add("dgm:relIds", "r:cs r:dm r:lo r:qs")

	const fmtKeys = `name val id type idx r:id uri
 x y cx cy w h l r t b flipV flipH rot bwMode
 lvl indent marB marT marL marR algn rtl defTabSz hangingPunct latinLnBrk eaLnBrk fontAlgn
 lang altLang sz i u strike kern cap baseline spc normalizeH noProof dirty err smtClean smtId bmk kumimoji
 char startAt typeface pitchFamily panose charset pos prst fmla path ang scaled red green blue lastClr hue sat lum
 lIns tIns rIns bIns anchor anchorCtr numCol spcCol rtlCol wrap vert vertOverflow horzOverflow forceAA
 fontScale lnSpcReduction spcFirstLastPara fromWordArt upright compatLnSpc txBox
 noChangeAspect noChangeShapeType noChangeArrowheads noAdjustHandles noEditPoints noMove noResize noRot
 noSelect noGrp noUngrp noCrop noDrilldown noTextEdit preferRelativeResize
 bandCol bandRow firstCol firstRow lastCol lastRow
 tx1 tx2 bg1 bg2 accent1 accent2 accent3 accent4 accent5 accent6 folHlink hlink
 preserve matchingName hdr ftr dt sldNum shadeToTitle
 dir cmpd lim len blurRad dist sx sy kx ky tx ty rotWithShape flip amt bright contrast rad
 fill stroke extrusionOk wR hR stAng swAng`
	register("p:", `sldSz notesSz sldMasterIdLst sldMasterId notesMasterIdLst notesMasterId handoutMasterIdLst handoutMasterId
 sldLayoutIdLst sldLayoutId txStyles titleStyle bodyStyle otherStyle defaultTextStyle hf clrMap clrMapOvr
 bg bgPr bgRef xfrm spPr grpSpPr style ext extLst`, style, fmtKeys)
	register("a:", `masterClrMapping overrideClrMapping ext extLst
 xfrm off chExt chOff avLst prstGeom custGeom gd gdLst ahLst cxnLst rect
 path pathLst moveTo pt lnTo arcTo quadBezTo cubicBezTo close prstTxWarp
 stCxn endCxn spLocks picLocks grpSpLocks cxnSpLocks graphicFrameLocks
 solidFill noFill gradFill pattFill grpFill gs gsLst lin bgClr fgClr stretch tile fillRect fillToRect srcRect
 ln lnRef fillRef effectRef fontRef prstDash round bevel miter headEnd tailEnd
 effectLst effectDag glow innerShdw outerShdw
 schemeClr srgbClr scrgbClr sysClr prstClr hslClr lum lumMod lumOff satMod satOff hueMod hueOff
 tint shade alpha alphaModFix duotone grayscl
 bodyPr lstStyle noAutofit spAutoFit normAutofit pPr rPr endParaRPr defPPr defRPr
 lvl1pPr lvl2pPr lvl3pPr lvl4pPr lvl5pPr lvl6pPr lvl7pPr lvl8pPr lvl9pPr
 latin ea cs sym rtl highlight lnSpc spcBef spcAft spcPct spcPts tab tabLst
 buNone buChar buAutoNum buBlip buClr buClrTx buFont buFontTx buSzTx buSzPct buSzPts
 tblPr tblGrid gridCol tcPr lnT lnB lnL lnR lnTlToBr lnBlToTr tableStyleId`, style, fmtKeys)
	register("", "p14:creationId p14:modId p14:section p14:sectionLst p14:sldId p14:sldIdLst a14:useLocalDpi a16:creationId a16:rowId a16:colId", style, fmtKeys)
	const animationKeys = `id dur p14:dur spd advClick advTm dir orient thruBlk spokes loop
 presetClass presetID presetSubtype restart fill syncBehavior tmFilter evtFilter display masterRel grpId bldLvl
 afterEffect nodePh nodeType repeatDur repeatCount accel decel autoRev concurrent prevAc nextAc evt delay val type backwards
 spid st end tm fmla by from to calcMode valueType clrSpc transition filter prLst path origin pathEditMode
 ptsTypes rAng zoomContents x y z cmd additive accumulate xfrmType override attrName vol mute numSld showWhenStopped
 uiExpand build advAuto rev animBg autoUpdate animInsideBg bldAsOne r:link r:embed r:id`
	register("p:", `transition timing tnLst bldLst par seq excl cTn childTnLst subTnLst
 cond stCondLst endCondLst prevCondLst nextCondLst endSync rtn tn iterate tmAbs tmPct
 anim animClr animEffect animMotion animRot animScale cmd set cBhvr cMediaNode attrName attrNameLst
 tgtEl spTgt sldTgt inkTgt sndTgt subSp txEl pRg charRg tav tavLst val strVal boolVal intVal fltVal clrVal
 by from to rCtr rgb hsl bldP bldDgm bldOleChart bldGraphic bldAsOne bldSub tmplLst tmpl graphicEl
 blinds checker circle comb cover cut diamond dissolve fade newsflash plus pull push random randomBar split
 strips wedge wheel wipe zoom sndAc stSnd endSnd`, effect, animationKeys)
	register("p14:", "doors prism window ripple glitter flash flip fade shred warp", effect, animationKeys)
	return m
}()

func permitted(tag, key string) bool {
	switch key {
	case "xml:space", "mc:Ignorable", "mc:ProcessContent":
		return true
	}
	return schema[tag].keys[key]
}
