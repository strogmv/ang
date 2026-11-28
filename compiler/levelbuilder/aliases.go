package levelbuilder

import "github.com/strogmv/ang/compiler/pieces"

type PieceCatalog = pieces.PieceCatalog
type PieceKind = pieces.PieceKind
type PieceRect = pieces.PieceRect
type PieceCell = pieces.PieceCell
type PieceVolume = pieces.PieceVolume
type PieceCoverRule = pieces.PieceCoverRule

var builderRotatePieceRect = pieces.PieceRotateRect
var builderDerivedCover = pieces.PieceDerivedCover
var builderBodyPen = pieces.PieceBodyPen
var builderSegmentBoxHit = pieces.PieceSegmentBoxHit
var builderProbeCover = pieces.PieceProbeCover
