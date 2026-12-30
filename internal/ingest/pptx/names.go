package pptx

import "strings"

func set(list string) map[string]bool {
	m := map[string]bool{}
	for _, name := range strings.Fields(list) {
		m[name] = true
	}
	return m
}

// 구조와 서식을 구별한다. 서식도 자식을 순회하여 그림과 모르는 요소를 발견한다.
// 전환과 애니메이션의 제어 요소. 표시 설정 내부에서도 새 요소와 속성은 보고한다.
var effects = set(`p:timing p:transition p:tnLst p:bldLst p:par p:seq p:excl p:cTn p:childTnLst p:subTnLst
 p:stCondLst p:endCondLst p:prevCondLst p:nextCondLst p:cond p:endSync p:rtn p:tn p:iterate p:tmAbs p:tmPct
 p:anim p:animClr p:animEffect p:animMotion p:animRot p:animScale p:cmd p:set p:cBhvr p:cMediaNode
 p:attrNameLst p:attrName p:tgtEl p:spTgt p:sldTgt p:inkTgt p:sndTgt p:subSp p:txEl p:pRg p:charRg
 p:tavLst p:tav p:val p:strVal p:boolVal p:intVal p:fltVal p:clrVal p:by p:from p:to p:rCtr p:rgb p:hsl
 p:bldP p:bldDgm p:bldOleChart p:bldGraphic p:bldAsOne p:bldSub p:tmplLst p:tmpl p:graphicEl
 p:blinds p:checker p:circle p:comb p:cover p:cut p:diamond p:dissolve p:fade p:newsflash p:plus p:pull
 p:push p:random p:randomBar p:split p:strips p:wedge p:wheel p:wipe p:zoom p:sndAc p:stSnd p:endSnd
 p14:prism p14:doors p14:window p14:ripple p14:glitter p14:flash p14:flip p14:fade p14:shred p14:warp`)

var effectAttrs = set(`spd advClick advTm p14:dur dur dir orient thruBlk spokes loop id presetID presetClass presetSubtype
 restart fill syncBehavior tmFilter evtFilter display masterRel bldLvl grpId afterEffect nodeType nodePh
 repeatCount repeatDur accel decel autoRev concurrent prevAc nextAc evt delay val type backwards
 spid st end tm fmla by from to calcMode valueType clrSpc transition filter prLst path origin pathEditMode
 ptsTypes rAng zoomContents x y z cmd additive accumulate xfrmType override attrName vol mute numSld showWhenStopped
 uiExpand build advAuto rev animBg autoUpdate animInsideBg bldAsOne r:id r:embed r:link`)

var structure = set(`p:presentation p:sldIdLst p:sldId p:sld p:notes p:sldLayout p:sldMaster p:cSld p:spTree
 p:grpSp p:sp p:pic p:cxnSp p:graphicFrame p:nvSpPr p:nvGrpSpPr p:nvPicPr p:nvGraphicFramePr p:nvCxnSpPr
 p:cNvPr p:cNvSpPr p:cNvGrpSpPr p:cNvPicPr p:cNvGraphicFramePr p:cNvCxnSpPr p:nvPr p:ph
 p:txBody a:txBody a:p a:r a:t a:br a:fld a:hlinkClick a:hlinkHover a:hlinkMouseOver
 a:graphic a:graphicData a:tbl a:tr a:tc a:blip p:blipFill a:blipFill asvg:svgBlip
 c:chart dgm:relIds p:oleObj p:embed p:link a:videoFile a:audioFile a:wavAudioFile a:quickTimeFile
 p14:media p:video p:audio p:snd a:snd p:cmLst p:cm mc:AlternateContent mc:Choice mc:Fallback
 m:oMath m:oMathPara a14:m`)

var formatting = set(`p:sldSz p:notesSz p:sldMasterIdLst p:sldMasterId p:notesMasterIdLst p:notesMasterId
 p:handoutMasterIdLst p:handoutMasterId p:sldLayoutIdLst p:sldLayoutId p:defaultTextStyle p:txStyles
 p:titleStyle p:bodyStyle p:otherStyle p:hf p:clrMap p:clrMapOvr a:masterClrMapping a:overrideClrMapping
 p:spPr p:grpSpPr p:xfrm p:style p:bg p:bgPr p:bgRef p:extLst p:ext a:extLst a:ext
 p14:creationId p14:modId p14:sectionLst p14:section p14:sldIdLst p14:sldId a16:creationId a14:useLocalDpi
 a:xfrm a:off a:chOff a:chExt a:prstGeom a:avLst a:gd a:custGeom a:gdLst a:ahLst a:cxnLst a:rect
 a:pathLst a:path a:moveTo a:lnTo a:pt a:close a:cubicBezTo a:quadBezTo a:arcTo
 a:spLocks a:grpSpLocks a:picLocks a:graphicFrameLocks a:cxnSpLocks a:stCxn a:endCxn
 a:noFill a:solidFill a:gradFill a:gsLst a:gs a:lin a:pattFill a:grpFill a:fgClr a:bgClr a:stretch
 a:tile a:srcRect a:fillRect a:fillToRect a:ln a:prstDash a:round a:bevel a:miter a:headEnd a:tailEnd
 a:lnRef a:fillRef a:effectRef a:fontRef a:effectLst a:effectDag a:outerShdw a:innerShdw a:glow
 a:srgbClr a:schemeClr a:sysClr a:prstClr a:scrgbClr a:hslClr a:alpha a:alphaModFix a:lumMod a:lumOff
 a:satMod a:satOff a:shade a:tint a:hueMod a:hueOff a:duotone a:grayscl a:lum
 a:bodyPr a:lstStyle a:noAutofit a:normAutofit a:spAutoFit a:prstTxWarp a:pPr a:rPr a:endParaRPr
 a:defRPr a:defPPr a:lvl1pPr a:lvl2pPr a:lvl3pPr a:lvl4pPr a:lvl5pPr a:lvl6pPr a:lvl7pPr a:lvl8pPr a:lvl9pPr
 a:latin a:ea a:cs a:sym a:rtl a:highlight a:lnSpc a:spcBef a:spcAft a:spcPct a:spcPts a:tabLst a:tab
 a:buClrTx a:buClr a:buSzTx a:buSzPct a:buSzPts a:buFontTx a:buFont a:buNone a:buAutoNum a:buChar a:buBlip
 a:tblPr a:tblGrid a:gridCol a:tcPr a:lnL a:lnR a:lnT a:lnB a:lnTlToBr a:lnBlToTr a:tableStyleId
 a16:rowId a16:colId`)

func known(name string) bool { return structure[name] || formatting[name] || effects[name] }

var attrs = func() map[string]map[string]bool {
	out := map[string]map[string]bool{}
	for tags, keys := range map[string]string{
		"mc:Choice":      "Requires",
		"p:presentation": "serverZoom firstSlideNum showSpecialPlsOnTitleSld rtl removePersonalInfoOnSave compatMode strictFirstAndLastChars embedTrueTypeFonts saveSubsetFonts autoCompressPictures bookmarkIdSeed conformance",
		"p:sld":          "show showMasterSp showMasterPhAnim",
		"p:notes":        "showMasterSp showMasterPhAnim",
		"p:sldMaster":    "preserve",
		"p:sldLayout":    "showMasterSp showMasterPhAnim matchingName type preserve userDrawn",
		"p:sldId p:sldMasterId p:notesMasterId p:handoutMasterId p:sldLayoutId": "id r:id",
		"p:cSld":     "name",
		"p:cNvPr":    "id name descr title hidden",
		"p:cNvSpPr":  "txBox",
		"p:cNvPicPr": "preferRelativeResize",
		"p:nvPr":     "isPhoto userDrawn",
		"p:ph":       "type orient sz idx hasCustomPrompt",
		"p:sp p:grpSp p:cxnSp p:graphicFrame p:pic": "useBgFill bwMode",
		"p:oleObj":      "spid name showAsIcon progId imgW imgH r:id",
		"p:link":        "updateAutomatic",
		"a:graphicData": "uri",
		"a:tr":          "h",
		"a:tc":          "rowSpan gridSpan hMerge vMerge id",
		"a:fld":         "id type",
		"a:hlinkClick a:hlinkHover a:hlinkMouseOver": "r:id action tooltip tgtFrame history highlightClick endSnd invalidUrl",
		"a:blip asvg:svgBlip":                        "r:embed r:link cstate",
		"a:blipFill p:blipFill":                      "dpi rotWithShape",
		"c:chart":                                    "r:id",
		"dgm:relIds":                                 "r:dm r:lo r:qs r:cs",
		"a:videoFile a:audioFile a:wavAudioFile a:quickTimeFile p14:media p:snd a:snd p:audio p:video": "r:embed r:link r:id name builtIn contentType",
	} {
		for _, tag := range strings.Fields(tags) {
			out[tag] = set(keys)
		}
	}
	return out
}()

var styleAttrs = set(`id idx name type val uri r:id cx cy x y w h l t r b rot flipH flipV bwMode
 marL marR marT marB indent lvl algn defTabSz rtl eaLnBrk fontAlgn latinLnBrk hangingPunct
 lang altLang sz i u strike kern cap spc normalizeH baseline noProof dirty err smtClean smtId bmk kumimoji
 typeface panose pitchFamily charset char startAt pos prst fmla ang scaled path lastClr red green blue hue sat lum
 wrap lIns tIns rIns bIns numCol spcCol rtlCol anchor anchorCtr forceAA vert vertOverflow horzOverflow
 spcFirstLastPara fromWordArt upright compatLnSpc fontScale lnSpcReduction txBox
 noGrp noSelect noRot noChangeAspect noMove noResize noEditPoints noAdjustHandles noChangeArrowheads
 noChangeShapeType noTextEdit noUngrp noCrop noDrilldown preferRelativeResize
 firstRow firstCol lastRow lastCol bandRow bandCol
 bg1 tx1 bg2 tx2 accent1 accent2 accent3 accent4 accent5 accent6 hlink folHlink
 hdr ftr dt sldNum shadeToTitle matchingName preserve
 cap cmpd lim len dir blurRad dist sx sy kx ky rotWithShape tx ty flip amt rad bright contrast
 stroke fill extrusionOk wR hR stAng swAng`)

func allowed(name, key string) bool {
	return key == "xml:space" || key == "mc:Ignorable" || key == "mc:ProcessContent" || attrs[name][key] ||
		formatting[name] && styleAttrs[key] || effects[name] && effectAttrs[key]
}
