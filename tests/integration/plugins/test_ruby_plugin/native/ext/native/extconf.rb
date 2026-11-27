# writes a do-nothing Makefile, so the build needs no compiler or ruby headers
File.write("Makefile", "all:\n\t@true\ninstall:\n\t@true\nclean:\n\t@true\n")
