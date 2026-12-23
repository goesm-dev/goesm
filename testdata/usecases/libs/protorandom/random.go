// Package protorandom fills messages with random fields and hashes results,
// for the programs that compare how goesm and Go encode and decode protobuf
// messages (protojsonkinds and protowirekinds).
package protorandom

import (
	"fmt"
	"hash/fnv"
	"math"
	"math/rand/v2"
	"os"
	"strconv"
	"strings"

	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/reflect/protoreflect"
	"google.golang.org/protobuf/types/known/anypb"
	"google.golang.org/protobuf/types/known/timestamppb"
	kindsv1 "usecases/gen/kinds/v1"
)

// Rnd is the source of everything random.
var Rnd = rand.New(rand.NewPCG(1, 2))

var strs = []string{
	"", "a", "plain text", "quote\"s and \\ slashes /", "line\nbreak\ttab\r\b\f\x00\x01\x1f\x7f", "日本語", "é", "🎉 party", "\u2028<&>", "\ufffd",
	"Infinity", "NaN", "-1", "null", "[x]", "2024-02-29T12:00:00Z",
}

func str() string {
	if Rnd.IntN(300) == 0 {
		return "invalid \xff\xfe"
	}
	if Rnd.IntN(4) == 0 {
		return strings.Repeat(strs[Rnd.IntN(len(strs))], 1+Rnd.IntN(9))
	}
	return strs[Rnd.IntN(len(strs))]
}

func float() float64 {
	switch Rnd.IntN(8) {
	case 0:
		return []float64{0, math.Copysign(0, -1), math.NaN(), math.Inf(1), math.Inf(-1), math.MaxFloat64, math.SmallestNonzeroFloat64, 1e21, 1e20, 1e-6, 1e-7, 123456789012}[Rnd.IntN(12)]
	case 1:
		return math.Ldexp(1, Rnd.IntN(400)-200)
	case 2:
		return math.Float64frombits(Rnd.Uint64())
	case 3:
		return float64(Rnd.IntN(2000)) / 100
	}
	return float64(Rnd.IntN(200) - 100)
}

func float32s() float32 {
	switch Rnd.IntN(6) {
	case 0:
		return []float32{0, float32(math.Copysign(0, -1)), float32(math.NaN()), float32(math.Inf(1)), float32(math.Inf(-1)), math.MaxFloat32, math.SmallestNonzeroFloat32, 1e21, 1e20, 1e-6, 1e-7, 16777216, 16777217, 33554434}[Rnd.IntN(14)]
	case 1:
		return float32(math.Ldexp(1, Rnd.IntN(277)-149))
	case 2:
		return math.Float32frombits(Rnd.Uint32())
	}
	return float32(Rnd.IntN(2000)) / 100
}

func integer() int64 {
	switch Rnd.IntN(5) {
	case 0:
		return []int64{0, -1, math.MaxInt32, math.MinInt32, math.MaxInt64, math.MinInt64, 1<<53 - 1, 1 << 53, 1<<53 + 1, -1 << 53, 999999999999999, 1000000000000000}[Rnd.IntN(12)]
	case 1:
		return int64(Rnd.Uint64())
	}
	return Rnd.Int64N(1000) - 500
}

func raw() []byte {
	b := make([]byte, Rnd.IntN(9))
	for i := range b {
		b[i] = byte(Rnd.Uint32())
	}
	return b
}

func scalar(fd protoreflect.FieldDescriptor) protoreflect.Value {
	switch fd.Kind() {
	case protoreflect.BoolKind:
		return protoreflect.ValueOfBool(Rnd.IntN(2) == 0)
	case protoreflect.EnumKind:
		vs := fd.Enum().Values()
		if !fd.Enum().IsClosed() && Rnd.IntN(8) == 0 {
			return protoreflect.ValueOfEnum(protoreflect.EnumNumber(Rnd.IntN(9) - 4))
		}
		return protoreflect.ValueOfEnum(vs.Get(Rnd.IntN(vs.Len())).Number())
	case protoreflect.Int32Kind, protoreflect.Sint32Kind, protoreflect.Sfixed32Kind:
		return protoreflect.ValueOfInt32(int32(integer()))
	case protoreflect.Uint32Kind, protoreflect.Fixed32Kind:
		return protoreflect.ValueOfUint32(uint32(integer()))
	case protoreflect.Int64Kind, protoreflect.Sint64Kind, protoreflect.Sfixed64Kind:
		return protoreflect.ValueOfInt64(integer())
	case protoreflect.Uint64Kind, protoreflect.Fixed64Kind:
		return protoreflect.ValueOfUint64(uint64(integer()))
	case protoreflect.FloatKind:
		return protoreflect.ValueOfFloat32(float32s())
	case protoreflect.DoubleKind:
		return protoreflect.ValueOfFloat64(float())
	case protoreflect.StringKind:
		return protoreflect.ValueOfString(str())
	case protoreflect.BytesKind:
		return protoreflect.ValueOfBytes(raw())
	}
	panic(fd.Kind())
}

// Fill sets random fields of m, each with a chance of 1 in sparse.
func Fill(m protoreflect.Message, depth, sparse int) {
	md := m.Descriptor()
	set := func(name protoreflect.Name, v protoreflect.Value) { m.Set(md.Fields().ByName(name), v) }
	switch md.FullName() {
	case "google.protobuf.Timestamp":
		s := Rnd.Int64N(4e9) - 1e9
		if Rnd.IntN(6) == 0 {
			s = []int64{0, -1, -62135596800, 253402300799, -62135596801, 253402300800, 951782400, -86400, 4107542400}[Rnd.IntN(9)]
		}
		set("seconds", protoreflect.ValueOfInt64(s))
		set("nanos", protoreflect.ValueOfInt32([]int32{0, 0, 1, 999999999, 120000000, 123456000, 5000, -1, 1000000000}[min(Rnd.IntN(60), 8)%9*(Rnd.IntN(8)+1)/8%9]))
		return
	case "google.protobuf.Duration":
		s := Rnd.Int64N(2000) - 1000
		if Rnd.IntN(8) == 0 {
			s = []int64{315576000000, -315576000000, 315576000001}[Rnd.IntN(3)]
		}
		n := []int32{0, 500000000, 1000, 1, 999999999}[Rnd.IntN(5)]
		if s < 0 || s == 0 && Rnd.IntN(2) == 0 {
			n = -n
		}
		if Rnd.IntN(50) == 0 {
			n = -n
		}
		set("seconds", protoreflect.ValueOfInt64(s))
		set("nanos", protoreflect.ValueOfInt32(n))
		return
	case "google.protobuf.FieldMask":
		l := m.Mutable(md.Fields().ByName("paths")).List()
		for range Rnd.IntN(4) {
			l.Append(protoreflect.ValueOfString([]string{"a", "foo_bar", "foo_bar.baz_qux_x", "a1.b_2c", "_x", "x_"}[min(Rnd.IntN(30), Rnd.IntN(6))]))
		}
		if Rnd.IntN(20) == 0 {
			l.Append(protoreflect.ValueOfString([]string{"fooBar", "a__b", "", "a b", "a_1"}[Rnd.IntN(5)]))
		}
		return
	case "google.protobuf.Value":
		f := md.Fields()
		fd := f.Get(Rnd.IntN(f.Len()))
		if Rnd.IntN(40) == 0 {
			return // no kind: an error
		}
		if fd.Message() != nil {
			if depth <= 0 {
				fd = f.ByName("string_value")
			} else {
				Fill(m.Mutable(fd).Message(), depth-1, 2)
				return
			}
		}
		if fd.Kind() == protoreflect.DoubleKind && Rnd.IntN(10) != 0 {
			m.Set(fd, protoreflect.ValueOfFloat64(float64(Rnd.IntN(1000))/8))
			return
		}
		m.Set(fd, scalar(fd))
		return
	case "google.protobuf.Any":
		if Rnd.IntN(4) != 0 {
			a, _ := anypb.New(&kindsv1.Edition{Explicit: proto.String(str()), Number: proto.Int64(integer())})
			if Rnd.IntN(2) == 0 {
				a, _ = anypb.New(&timestamppb.Timestamp{Seconds: integer() % 1e9, Nanos: 5000})
			}
			proto.Merge(m.Interface(), a)
		}
		return
	}
	for i := range md.Fields().Len() {
		fd := md.Fields().Get(i)
		if fd.Cardinality() == protoreflect.Required && Rnd.IntN(4) != 0 {
			m.Set(fd, scalar(fd))
			continue
		}
		if Rnd.IntN(sparse) != 0 {
			continue
		}
		switch {
		case fd.IsList():
			l := m.Mutable(fd).List()
			for range Rnd.IntN(4) {
				if fd.Message() != nil {
					if depth > 0 {
						Fill(l.AppendMutable().Message(), depth-1, sparse+1)
					}
				} else {
					l.Append(scalar(fd))
				}
			}
		case fd.IsMap():
			mm := m.Mutable(fd).Map()
			for range Rnd.IntN(5) {
				k := scalar(fd.MapKey()).MapKey()
				if fd.MapValue().Message() != nil {
					if depth > 0 {
						Fill(mm.Mutable(k).Message(), depth-1, sparse+1)
					}
				} else {
					mm.Set(k, scalar(fd.MapValue()))
				}
			}
		case fd.Message() != nil:
			if depth > 0 {
				Fill(m.Mutable(fd).Message(), depth-1, sparse+1)
			}
		default:
			m.Set(fd, scalar(fd))
		}
	}
	if md.FullName() == "kinds.v1.Extendable" && Rnd.IntN(3) == 0 {
		proto.SetExtension(m.Interface(), kindsv1.E_ExtText, str())
		proto.SetExtension(m.Interface(), kindsv1.E_ExtNumbers, []int32{1, int32(integer())})
	}
}

var verbose = os.Getenv("VERBOSE") != ""

// A Part hashes the lines it is given.
type Part struct {
	Name string
	sum  uint64
	n    int
	errs int
}

// String is the summary of p.
func (p *Part) String() string {
	return fmt.Sprintf("%s: %d results, %d errors, %016x", p.Name, p.n, p.errs, p.sum)
}

// Add adds the line s.
func (p *Part) Add(s string) {
	if verbose {
		fmt.Printf("%s %d: %s\n", p.Name, p.n, s)
	}
	h := fnv.New64a()
	h.Write([]byte(strconv.FormatUint(p.sum, 16)))
	h.Write([]byte(s))
	p.sum = h.Sum64()
	p.n++
}

// ErrText is the text of err. protobuf's errors put a space or a no-break
// space after "proto:" by the hash of the binary.
func (p *Part) ErrText(err error) string {
	p.errs++
	return "error: " + strings.ReplaceAll(err.Error(), "\u00a0", " ")
}

// Each calls check for each type of message, with its name, a function that
// makes random messages of it, and how many to check: count, or COUNT in the
// environment.
func Each(count int, check func(name string, count int, make func() proto.Message)) {
	if n, err := strconv.Atoi(os.Getenv("COUNT")); err == nil {
		count = n
	}
	for _, c := range []struct {
		m             proto.Message
		depth, sparse int
	}{
		{&kindsv1.Scalars{}, 0, 2},
		{&kindsv1.Optionals{}, 1, 2},
		{&kindsv1.Lists{}, 2, 2},
		{&kindsv1.Maps{}, 2, 2},
		{&kindsv1.OneOf{}, 2, 2},
		{&kindsv1.Known{}, 3, 3},
		{&kindsv1.Everything{}, 4, 3},
		{&kindsv1.Edition{}, 3, 2},
		{&kindsv1.Mixed{}, 3, 2},
	} {
		check(string(c.m.ProtoReflect().Descriptor().Name()), count, func() proto.Message {
			x := c.m.ProtoReflect().New()
			Fill(x, c.depth, c.sparse)
			return x.Interface()
		})
	}
}
