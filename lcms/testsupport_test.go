package lcms

import (
	"encoding/binary"
	"sync"
)

// Test-only tag descriptors. In production these live in W8b's tagdesc.go
// (which owns all registerBuiltinTag calls). To let this file's tests exercise
// the container read/write paths independently, we register the descriptors for
// the tags served by W8a's types here — but only when they are not already
// registered, so once W8b's real table is merged this becomes a no-op and there
// is no double registration or divergence.
//
// The DecideType selectors referenced below (decideXYZType, decideTextType,
// decideTextDescType, decideCurveType) are defined in types_base.go.

var registerTestDescriptorsOnce sync.Once

func registerTestTagDescriptors() {
	registerTestDescriptorsOnce.Do(func() {
		add := func(sig TagSignature, elem uint32, types []TagTypeSignature, decide func(float64, any) TagTypeSignature) {
			if defaultContext.getTagDescriptor(sig) != nil {
				return // W8b (or a prior test) already registered it
			}
			registerBuiltinTag(sig, &TagDescriptor{ElemCount: elem, SupportedTypes: types, DecideType: decide})
		}

		// 0x17A505B8 = cmsCorbisBrokenXYZtype, 0x9478ee00 = cmsMonacoBrokenCurveType
		// (literals, not named constants, to avoid colliding with W8b's tagdesc.go).
		xyz := []TagTypeSignature{SigXYZType, 0x17A505B8}
		curve := []TagTypeSignature{SigCurveType, SigParametricCurveType, 0x9478ee00}
		textDesc := []TagTypeSignature{SigTextDescriptionType, SigMultiLocalizedUnicodeType, SigTextType}
		textType := []TagTypeSignature{SigTextType, SigMultiLocalizedUnicodeType, SigTextDescriptionType}
		sigT := []TagTypeSignature{SigSignatureType}
		dataT := []TagTypeSignature{SigDataType}

		add(SigRedColorantTag, 1, xyz, decideXYZType)
		add(SigGreenColorantTag, 1, xyz, decideXYZType)
		add(SigBlueColorantTag, 1, xyz, decideXYZType)
		add(SigRedTRCTag, 1, curve, decideCurveType)
		add(SigGreenTRCTag, 1, curve, decideCurveType)
		add(SigBlueTRCTag, 1, curve, decideCurveType)
		add(SigCalibrationDateTimeTag, 1, []TagTypeSignature{SigDateTimeType}, nil)
		add(SigCharTargetTag, 1, []TagTypeSignature{SigTextType}, nil)
		add(SigChromaticAdaptationTag, 9, []TagTypeSignature{SigS15Fixed16ArrayType}, nil)
		add(SigChromaticityTag, 1, []TagTypeSignature{SigChromaticityType}, nil)
		add(SigColorantOrderTag, 1, []TagTypeSignature{SigColorantOrderType}, nil)
		add(SigColorantTableTag, 1, []TagTypeSignature{SigColorantTableType}, nil)
		add(SigColorantTableOutTag, 1, []TagTypeSignature{SigColorantTableType}, nil)
		add(SigCopyrightTag, 1, textType, decideTextType)
		add(SigDateTimeTag, 1, []TagTypeSignature{SigDateTimeType}, nil)
		add(SigDeviceMfgDescTag, 1, textDesc, decideTextDescType)
		add(SigDeviceModelDescTag, 1, textDesc, decideTextDescType)
		add(SigGrayTRCTag, 1, []TagTypeSignature{SigCurveType, SigParametricCurveType}, decideCurveType)
		add(SigLuminanceTag, 1, []TagTypeSignature{SigXYZType}, nil)
		add(SigMediaBlackPointTag, 1, xyz, nil)
		add(SigMediaWhitePointTag, 1, xyz, nil)
		add(SigNamedColor2Tag, 1, []TagTypeSignature{SigNamedColor2Type}, nil)
		add(SigProfileDescriptionTag, 1, textDesc, decideTextDescType)
		add(SigProfileSequenceDescTag, 1, []TagTypeSignature{SigProfileSequenceDescType}, nil)
		add(SigTechnologyTag, 1, sigT, nil)
		add(SigColorimetricIntentImageStateTag, 1, sigT, nil)
		add(SigPerceptualRenderingIntentGamutTag, 1, sigT, nil)
		add(SigSaturationRenderingIntentGamutTag, 1, sigT, nil)
		add(SigMeasurementTag, 1, []TagTypeSignature{SigMeasurementType}, nil)
		add(SigPs2CRD0Tag, 1, dataT, nil)
		add(SigPs2CRD1Tag, 1, dataT, nil)
		add(SigPs2CRD2Tag, 1, dataT, nil)
		add(SigPs2CRD3Tag, 1, dataT, nil)
		add(SigPs2CSATag, 1, dataT, nil)
		add(SigPs2RenderingIntentTag, 1, dataT, nil)
		add(SigViewingCondDescTag, 1, textDesc, decideTextDescType)
		add(SigUcrBgTag, 1, []TagTypeSignature{SigUcrBgType}, nil)
		add(SigCrdInfoTag, 1, []TagTypeSignature{SigCrdInfoType}, nil)
		add(SigScreeningDescTag, 1, []TagTypeSignature{SigTextDescriptionType}, nil)
		add(SigViewingConditionsTag, 1, []TagTypeSignature{SigViewingConditionsType}, nil)
		add(SigScreeningTag, 1, []TagTypeSignature{SigScreeningType}, nil)
		add(SigVcgtTag, 1, []TagTypeSignature{SigVcgtType}, nil)
		add(SigProfileSequenceIdTag, 1, []TagTypeSignature{SigProfileSequenceIdType}, nil)
		add(SigProfileDescriptionMLTag, 1, []TagTypeSignature{SigMultiLocalizedUnicodeType}, nil)
		add(SigcicpTag, 1, []TagTypeSignature{SigcicpType}, nil)
		add(SigArgyllArtsTag, 9, []TagTypeSignature{SigS15Fixed16ArrayType}, nil)
		add(SigMHC2Tag, 1, []TagTypeSignature{SigMHC2Type}, nil)
	})
}

// ownedWrittenTypes is the set of tag-type signatures W8a's handlers emit on
// write (the canonical types picked by SupportedTypes[0]/DecideType, excluding
// the read-only "broken" variants). The differential test compares only tag
// blocks whose serialized type is in this set.
var ownedWrittenTypes = map[TagTypeSignature]bool{
	SigXYZType:                   true,
	SigChromaticityType:          true,
	SigColorantOrderType:         true,
	SigUInt8ArrayType:            true,
	SigUInt32ArrayType:           true,
	SigUInt64ArrayType:           true,
	SigS15Fixed16ArrayType:       true,
	SigU16Fixed16ArrayType:       true,
	SigSignatureType:             true,
	SigTextType:                  true,
	SigDataType:                  true,
	SigTextDescriptionType:       true,
	SigCurveType:                 true,
	SigParametricCurveType:       true,
	SigDateTimeType:              true,
	SigMeasurementType:           true,
	SigMultiLocalizedUnicodeType: true,
	SigColorantTableType:         true,
	SigNamedColor2Type:           true,
	SigProfileSequenceDescType:   true,
	SigProfileSequenceIdType:     true,
	SigUcrBgType:                 true,
	SigCrdInfoType:               true,
	SigScreeningType:             true,
	SigViewingConditionsType:     true,
	SigVcgtType:                  true,
	SigcicpType:                  true,
	SigMHC2Type:                  true,
	SigDictType:                  true,
}

// tagBlock describes one tag's serialized bytes within a saved profile.
type tagBlock struct {
	sig     TagSignature
	typeSig TagTypeSignature
	bytes   []byte
	offset  uint32
	size    uint32
}

// parseTagDirectory extracts the per-tag blocks from a saved ICC profile.
func parseTagDirectory(profile []byte) map[TagSignature]tagBlock {
	out := map[TagSignature]tagBlock{}
	if len(profile) < 132 {
		return out
	}
	count := binary.BigEndian.Uint32(profile[128:])
	if uint64(132)+uint64(count)*12 > uint64(len(profile)) {
		return out
	}
	for i := uint32(0); i < count; i++ {
		base := 132 + i*12
		sig := TagSignature(binary.BigEndian.Uint32(profile[base:]))
		off := binary.BigEndian.Uint32(profile[base+4:])
		sz := binary.BigEndian.Uint32(profile[base+8:])
		if uint64(off)+uint64(sz) > uint64(len(profile)) || sz < 4 {
			continue
		}
		blk := profile[off : off+sz]
		typeSig := TagTypeSignature(binary.BigEndian.Uint32(blk[:4]))
		if _, dup := out[sig]; dup {
			continue
		}
		out[sig] = tagBlock{
			sig:     sig,
			typeSig: typeSig,
			bytes:   blk,
			offset:  off,
			size:    sz,
		}
	}
	return out
}
