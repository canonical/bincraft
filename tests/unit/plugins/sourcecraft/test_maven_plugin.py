from bincraft.plugins.sourcecraft.maven_plugin import MavenPlugin
from craft_parts import Part, PartInfo, ProjectInfo


def test_get_build_commands(tmp_path, monkeypatch):
    monkeypatch.chdir(tmp_path)

    cache_dir = tmp_path / "cache"
    cache_dir.mkdir()
    part_info = PartInfo(
        project_info=ProjectInfo(
            application_name="testcraft",
            cache_dir=cache_dir,
        ),
        part=Part("my-part", {}),
    )
    properties = MavenPlugin.properties_class.unmarshal({"source": "."})
    plugin = MavenPlugin(properties=properties, part_info=part_info)

    commands = plugin.get_build_commands()

    settings_path = part_info.part_build_subdir / ".parts/.m2/settings.xml"
    deploy_dir = part_info.part_install_dir / "maven-use"

    assert f"mvn -s {settings_path} deploy" in commands
    assert (
        f"find {deploy_dir} \\( -name '*.md5' -o -name '*.sha1' \\) -delete" in commands
    )
