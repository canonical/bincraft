project('kinds', 'c', version: '1.0')
add_languages('vala', required: false)
add_languages(['cpp'], required: false)

cc = meson.get_compiler('c')

# pkg-config
dependency('zlib', method: 'pkg-config', required: false)
# cmake
dependency('ZLIB', method: 'cmake', required: false, modules: ['ZLIB::ZLIB'])
# config-tool
dependency('sdl2', method: 'config-tool', required: false)
# system and builtin
dependency('threads')
dependency('openmp', required: false)
dependency('dl')
# any method, found through an alias (curses -> ncursesw)
dependency('curses', required: false)
# dependencies with their own detection and modules
dependency('boost', modules: ['regex'], required: false)
dependency('qt5', modules: ['Core'], required: false)
dependency('gtest', required: false)
# version constraint and a feature option that is not known statically
dependency('sdl2', required: get_option('sdl'), version: '>=2.0')
# fallback subproject
dependency('foo-missing', required: false, fallback: ['foo', 'foo_dep'])
# names only known to a loop, through a variable and directly
loop_deps = ['gio-2.0', 'gmodule-2.0']
foreach name : loop_deps
  dependency(name, required: false)
endforeach
foreach name, method : {'ZLIB': 'cmake'}
  dependency(name, method: method, required: false)
endforeach
# a name that cannot be known statically
dependency(meson.project_name(), required: false)
# only reached when a feature is enabled
if get_option('sdl').enabled()
  dependency('libpng', required: false)
endif
# libraries and programs are not dependencies for meson
cc.find_library('m', required: false)
cc.find_library('z', required: false, has_headers: ['zlib.h'])
cc.find_library('nonexistent', required: false)
find_program('sh')
subdir('extra')
