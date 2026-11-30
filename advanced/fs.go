package advanced

import (
	"errors"
	"fmt"
	"io/fs"
	"path"
	"strings"

	"github.com/knadh/koanf/parsers/json"
	"github.com/knadh/koanf/parsers/yaml"
	"github.com/knadh/koanf/v2"
)

// AddFS adds a JSON or YAML file read from a caller-owned filesystem (such as
// embed.FS or os.DirFS) in normal source priority order.
func (b *Builder[T]) AddFS(filesystem fs.FS, name string) *Builder[T] {
	if filesystem == nil {
		b.err = errors.Join(b.err, errors.New("configuration filesystem is required"))
		return b
	}
	if !fs.ValidPath(name) {
		b.err = errors.Join(b.err, &fs.PathError{Op: "read", Path: name, Err: fs.ErrInvalid})
		return b
	}
	var parser koanf.Parser
	switch strings.ToLower(path.Ext(name)) {
	case ".json":
		parser = json.Parser()
	case ".yml", ".yaml":
		parser = yaml.Parser()
	default:
		b.err = errors.Join(b.err, fmt.Errorf("unsupported configuration extension: %s", name))
		return b
	}
	b.sources = append(b.sources, source{
		provider: &fsProvider{fsys: filesystem, name: name},
		parser:   parser,
	})
	return b
}

type fsProvider struct {
	fsys fs.FS
	name string
}

func (p *fsProvider) Read() (map[string]any, error) {
	return nil, errors.New("filesystem source requires a parser")
}

func (p *fsProvider) ReadBytes() ([]byte, error) {
	return fs.ReadFile(p.fsys, p.name)
}
