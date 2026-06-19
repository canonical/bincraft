include flags.mk

list = \
	ASFLAGS \
	ASFLAGS_FOR_BUILD \
	CFLAGS \
	CFLAGS_FOR_BUILD \
	CPPFLAGS \
	CPPFLAGS_FOR_BUILD \
	CXXFLAGS \
	CXXFLAGS_FOR_BUILD \
	DFLAGS \
	DFLAGS_FOR_BUILD \
	FCFLAGS \
	FCFLAGS_FOR_BUILD \
	FFLAGS \
	FFLAGS_FOR_BUILD \
	LDFLAGS \
	LDFLAGS_FOR_BUILD \
	OBJCFLAGS \
	OBJCFLAGS_FOR_BUILD \
	OBJCXXFLAGS \
	OBJCXXFLAGS_FOR_BUILD \
	RUSTFLAGS \
	RUSTFLAGS_FOR_BUILD

compare:
	@$(foreach i,$(list), \
		echo "Compare $(i) to EXPECTED_$(i)"; \
		echo "$($(i))"; \
		echo "$(EXPECTED_$(i))"; \
		test "$($(i))" = "$(EXPECTED_$(i))" || exit 1; \
	)

install:
	touch -f /root/project/.test_complete
