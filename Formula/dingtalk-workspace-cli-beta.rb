class DingtalkWorkspaceCliBeta < Formula
  desc "Automate DingTalk workspace tasks from the terminal (beta channel)"
  homepage "https://github.com/DingTalk-Real-AI/dingtalk-workspace-cli"
  version "1.0.73-beta.3"
  license "Apache-2.0"
  keg_only "it is the beta channel and conflicts with dingtalk-workspace-cli"

  on_macos do
    if Hardware::CPU.arm?
      url "https://github.com/DingTalk-Real-AI/dingtalk-workspace-cli/releases/download/v1.0.73-beta.3/dws-darwin-arm64.tar.gz"
      sha256 "3f4bcebe377e3e85b20f439b41d0967ace5083a4ab4c9cf1bb075d3a9aa343ac"
    else
      url "https://github.com/DingTalk-Real-AI/dingtalk-workspace-cli/releases/download/v1.0.73-beta.3/dws-darwin-amd64.tar.gz"
      sha256 "f635699518eb08513105634d4d981f00b1379a567b9989caf7694ca3a8971d00"
    end
  end

  on_linux do
    if Hardware::CPU.arm?
      url "https://github.com/DingTalk-Real-AI/dingtalk-workspace-cli/releases/download/v1.0.73-beta.3/dws-linux-arm64.tar.gz"
      sha256 "b681aca621cca1fb0ac5a5a561ccd3973f6460a7a2cacb915b0fb3521789ac13"
    else
      url "https://github.com/DingTalk-Real-AI/dingtalk-workspace-cli/releases/download/v1.0.73-beta.3/dws-linux-amd64.tar.gz"
      sha256 "ba2728bb1ae79d1c93e0f91fd28becf0737307a7cdacd31bf71ac56741815f5e"
    end
  end

  resource "skills" do
    url "https://github.com/DingTalk-Real-AI/dingtalk-workspace-cli/releases/download/v1.0.73-beta.3/dws-skills.zip"
    sha256 "0616ac7333c5478fb51f6970f05f06112eac50d7f256fe354fabac1320476d7e"
  end

  def install
    root = Dir["dws-*"].find { |entry| File.directory?(entry) } || "."
    binary = File.join(root, "dws")
    raise "binary not found: #{binary}" unless File.exist?(binary)

    libexec.install binary => "dws"
    bin.install_symlink libexec/"dws"

    %w[LICENSE NOTICE README.md CHANGELOG.md].each do |name|
      source = File.join(root, name)
      pkgshare.install source if File.exist?(source)
    end

    skill_dest = pkgshare/"skills"
    resource("skills").stage do
      skill_dest.install "multi"
    end
  end

  def caveats
    <<~EOS
      Agent Skills are bundled in #{pkgshare}/skills/multi.
      Run `dws skill setup` to install them into your Agent directories.
      This beta is keg-only. Add #{opt_bin} to PATH to use its `dws` binary.
    EOS
  end

  test do
    assert_match version.to_s, shell_output("#{bin}/dws version")
  end
end
