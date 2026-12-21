package config

import (
	"log"

	"github.com/opentoys/pkg/env"
	"github.com/opentoys/pkg/runtimex/validate"
)

var Config struct {
	App
	Login
	Store
}

type App struct {
	Name string `env:"APP_NAME,AppServer" validate:"min=1"`
	Port string `env:"APP_PORT,:8123"`
}

type Login struct {
	Token string `env:"APP_TOKEN" validate:"min=1"`
}

type Store struct {
	Path string `env:"APP_STORE_PATH,data.db" validate:"min=1"`
}

func Load(envs ...string) {
	var data = make(map[string]string)
	env.Parsefile(func(k, v string) { data[k] = v }, envs...)
	for _, v := range []any{&Config.App, &Config.Store, &Config.Login} {
		env.Load(data, v)
		if e := validate.Validate(v); e != nil {
			log.Fatalln(e)
		}
	}
}
