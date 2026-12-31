//go:build recognize

package facerec

import (
	"fmt"
	"image"
	"sync"

	ort "github.com/yalue/onnxruntime_go"
)

// Supported reports whether this build can compute face embeddings.
const Supported = true

// inSize is the model's square input side in pixels (ArcFace/MobileFace: 112).
const inSize = 112

var (
	initOnce sync.Once
	initErr  error
)

// initEnv initializes the ONNX Runtime once per process.
func initEnv(lib string) error {
	initOnce.Do(func() {
		if lib != "" {
			ort.SetSharedLibraryPath(lib)
		}
		initErr = ort.InitializeEnvironment()
	})
	return initErr
}

type onnxRecognizer struct {
	mu      sync.Mutex
	session *ort.AdvancedSession
	in      *ort.Tensor[float32]
	out     *ort.Tensor[float32]
	inData  []float32
	margin  float64
}

// New loads the ONNX face-embedding model and prepares a reusable session.
func New(cfg Config) (Recognizer, error) {
	if cfg.ModelPath == "" {
		return nil, fmt.Errorf("facerec: model path is required")
	}
	if err := initEnv(cfg.LibraryPath); err != nil {
		return nil, fmt.Errorf("facerec: onnxruntime init: %w", err)
	}
	ins, outs, err := ort.GetInputOutputInfo(cfg.ModelPath)
	if err != nil {
		return nil, fmt.Errorf("facerec: read model: %w", err)
	}
	if len(ins) == 0 || len(outs) == 0 {
		return nil, fmt.Errorf("facerec: model has no inputs or outputs")
	}
	inData := make([]float32, 3*inSize*inSize)
	in, err := ort.NewTensor(ort.NewShape(1, 3, inSize, inSize), inData)
	if err != nil {
		return nil, fmt.Errorf("facerec: input tensor: %w", err)
	}
	outShape := fixedShape(outs[0].Dimensions)
	out, err := ort.NewEmptyTensor[float32](outShape)
	if err != nil {
		in.Destroy()
		return nil, fmt.Errorf("facerec: output tensor: %w", err)
	}
	sess, err := ort.NewAdvancedSession(cfg.ModelPath,
		[]string{ins[0].Name}, []string{outs[0].Name},
		[]ort.Value{in}, []ort.Value{out}, nil)
	if err != nil {
		in.Destroy()
		out.Destroy()
		return nil, fmt.Errorf("facerec: create session: %w", err)
	}
	margin := cfg.Margin
	if margin <= 0 {
		margin = 0.25
	}
	return &onnxRecognizer{session: sess, in: in, out: out, inData: inData, margin: margin}, nil
}

// fixedShape replaces a dynamic batch dimension (-1) with 1.
func fixedShape(dims ort.Shape) ort.Shape {
	s := make(ort.Shape, len(dims))
	for i, d := range dims {
		if d < 1 {
			d = 1
		}
		s[i] = d
	}
	return s
}

func (r *onnxRecognizer) Embed(img image.Image, box image.Rectangle) ([]float32, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.preprocess(img, box)
	if err := r.session.Run(); err != nil {
		return nil, fmt.Errorf("facerec: inference: %w", err)
	}
	src := r.out.GetData()
	v := make([]float32, len(src))
	copy(v, src)
	return normalize(v), nil
}

// preprocess fills r.inData with the normalized NCHW RGB crop of the face.
func (r *onnxRecognizer) preprocess(img image.Image, box image.Rectangle) {
	b := img.Bounds()
	// Expand the box by the margin and make it square around its centre.
	cx, cy := box.Min.X+box.Dx()/2, box.Min.Y+box.Dy()/2
	side := box.Dx()
	if box.Dy() > side {
		side = box.Dy()
	}
	side = int(float64(side) * (1 + 2*r.margin))
	half := side / 2
	plane := inSize * inSize
	for oy := 0; oy < inSize; oy++ {
		// Map output pixel centre to source coordinate (nearest sampling).
		sy := cy - half + int((float64(oy)+0.5)/inSize*float64(side))
		if sy < b.Min.Y {
			sy = b.Min.Y
		} else if sy >= b.Max.Y {
			sy = b.Max.Y - 1
		}
		for ox := 0; ox < inSize; ox++ {
			sx := cx - half + int((float64(ox)+0.5)/inSize*float64(side))
			if sx < b.Min.X {
				sx = b.Min.X
			} else if sx >= b.Max.X {
				sx = b.Max.X - 1
			}
			cr, cg, cb, _ := img.At(sx, sy).RGBA()
			// (v-127.5)/127.5 for each channel, as insightface recognition expects.
			i := oy*inSize + ox
			r.inData[i] = (float32(cr>>8) - 127.5) / 127.5
			r.inData[plane+i] = (float32(cg>>8) - 127.5) / 127.5
			r.inData[2*plane+i] = (float32(cb>>8) - 127.5) / 127.5
		}
	}
}

func (r *onnxRecognizer) Close() error {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.session != nil {
		r.session.Destroy()
		r.session = nil
	}
	if r.in != nil {
		r.in.Destroy()
		r.in = nil
	}
	if r.out != nil {
		r.out.Destroy()
		r.out = nil
	}
	return nil
}
