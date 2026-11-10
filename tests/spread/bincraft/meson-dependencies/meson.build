project('meson-dependencies', 'c', version: '0.1')

yaml = dependency('yaml-0.1')
m = meson.get_compiler('c').find_library('m')

executable('hello-yaml', 'main.c', dependencies: [yaml, m], install: true)
