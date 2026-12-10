package bubblelint

import (
	"go/ast"
	"go/constant"
	"go/token"
	"go/types"
	"unicode/utf8"

	"golang.org/x/tools/go/cfg"
)

// go/cfg supplies edges, but intentionally omits switch comparisons and range
// iteration predicates. Annotate them centrally for both local and fact flow.
// Predicates read values only: expression effects stay in their original node.
type flowPredicate struct {
	Kind        byte // b: bool, =: switch, f/n: first/next range iteration
	Left, Right ast.Expr
}

func (c *checker) flowPredicates(body *ast.BlockStmt, graph *cfg.CFG) map[*cfg.Block]flowPredicate {
	predicates := make(map[*cfg.Block]flowPredicate)
	switches := make(map[*ast.CaseClause]*ast.SwitchStmt)
	ast.Inspect(body, func(node ast.Node) bool {
		if _, closure := node.(*ast.FuncLit); closure {
			return false
		}
		if statement, ok := node.(*ast.SwitchStmt); ok {
			for _, clause := range statement.Body.List {
				switches[clause.(*ast.CaseClause)] = statement
			}
		}
		return true
	})
	for _, block := range graph.Blocks {
		if condition := flowCondition(block); condition != nil {
			predicates[block] = flowPredicate{Kind: 'b', Left: condition}
		} else if len(block.Succs) == 2 && block.Succs[0].Kind == cfg.KindSwitchCaseBody && len(block.Nodes) != 0 {
			clause := block.Succs[0].Stmt.(*ast.CaseClause)
			if statement := switches[clause]; statement != nil {
				right, _ := block.Nodes[len(block.Nodes)-1].(ast.Expr)
				if statement.Tag == nil {
					predicates[block] = flowPredicate{Kind: 'b', Left: right}
				} else {
					predicates[block] = flowPredicate{Kind: '=', Left: statement.Tag, Right: right}
				}
			}
		}
		if block.Kind != cfg.KindRangeLoop || len(block.Succs) != 2 {
			continue
		}
		statement := block.Stmt.(*ast.RangeStmt)
		// Separate entry from recurrence. A known nonempty range must enter
		// its body; a known one-element range cannot execute a second time.
		// This also prevents an invented exit before a nonreturning body.
		repeat := &cfg.Block{Index: int32(len(graph.Blocks)), Kind: block.Kind, Stmt: block.Stmt, Succs: append([]*cfg.Block{}, block.Succs...)}
		for _, predecessor := range graph.Blocks {
			inside := predecessor == block.Succs[0] || predecessor.Stmt != nil && predecessor.Stmt.Pos() >= statement.Body.Pos() && predecessor.Stmt.End() <= statement.Body.End()
			if inside {
				for i, successor := range predecessor.Succs {
					if successor == block {
						predecessor.Succs[i] = repeat
					}
				}
			}
		}
		graph.Blocks = append(graph.Blocks, repeat)
		predicates[block] = flowPredicate{Kind: 'f', Left: statement.X}
		predicates[repeat] = flowPredicate{Kind: 'n', Left: statement.X}
	}
	return predicates
}

func arrayRangeSize(typ types.Type) (int64, bool) {
	if typ == nil {
		return 0, false
	}
	if pointer, ok := typ.Underlying().(*types.Pointer); ok {
		typ = pointer.Elem()
	}
	if array, ok := typ.Underlying().(*types.Array); ok {
		return array.Len(), true
	}
	return 0, false
}

func rangePredicate(size scalar, first bool) scalar {
	if size.Kind == constant.String {
		size = scalarOf(constant.MakeInt64(int64(utf8.RuneCountInString(size.Real))))
	}
	if size.Kind == constant.Int {
		value := size.value()
		if first {
			return scalarOf(constant.MakeBool(constant.Sign(value) > 0))
		}
		if constant.Compare(value, token.LEQ, constant.MakeInt64(1)) {
			return scalarOf(constant.MakeBool(false))
		}
	}
	return scalar{}
}

func (c *checker) predicateValue(predicate flowPredicate, s state) byte {
	left := scalarOf(constant.MakeBool(true))
	if predicate.Left != nil {
		left = c.scalarValue(predicate.Left, s)
	}
	switch predicate.Kind {
	case 'b':
		return left.truth()
	case '=':
		return binaryScalar(token.EQL, left, c.scalarValue(predicate.Right, s), scalarType{Kind: types.Bool}).truth()
	case 'f', 'n':
		if length, known := arrayRangeSize(c.pass.TypesInfo.TypeOf(predicate.Left)); known {
			left = scalarOf(constant.MakeInt64(length))
		}
		value := c.argument(predicate.Left, s)
		if length, known := arrayRangeSize(c.pass.TypesInfo.TypeOf(predicate.Left)); known {
			value = argumentValue{scalar: integerScalar(length)}
		}
		return rangeValue(value, predicate.Kind == 'f').truth()
	}
	return 0
}
