

export GOPATH="$HOME/src/go"
export GOMODCACHE=$GOPATH/pkg/mod

make

bin/gallery -config config1.yaml
