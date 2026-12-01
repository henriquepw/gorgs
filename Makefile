.PHONY: run build test install clean

run:
	go run . $(ARGS)

build:
	go build -o gorgs .

test:
	go test ./...

install:
	go install .

clean:
	rm -f gorgs
