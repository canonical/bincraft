// A simple program that uses the toml and text packages to output 'toml:test-toml,text:en-US'

package main

import (
	"fmt"

	"github.com/BurntSushi/toml"
	"golang.org/x/text/language"
)

type Config struct {
	Value string    `yaml:"value" toml:"value"`
}

func main() {
	// use the toml package
	tomlData := `value = "test-toml"`
	var tomlConfig Config
	toml.Decode(tomlData, &tomlConfig)
	fmt.Print("toml:", tomlConfig.Value, ",")

	// use the text package
	tag := language.Make("en-US")
	fmt.Println("text:", tag)
}
