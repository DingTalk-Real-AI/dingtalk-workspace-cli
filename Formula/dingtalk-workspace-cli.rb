class DingtalkWorkspaceCli < Formula
  desc "Automate DingTalk workspace tasks from the terminal"
  homepage "https://github.com/DingTalk-Real-AI/dingtalk-workspace-cli"
  version "1.0.74"
  license "Apache-2.0"


  on_macos do
    if Hardware::CPU.arm?
      url "https://github.com/DingTalk-Real-AI/dingtalk-workspace-cli/releases/download/v1.0.74/dws-darwin-arm64.tar.gz"
      sha256 "dbfbfd068267e950c9e5e0316b511781dad825dc0bb140b2f03f92ce90d91d1e"
    else
      url "https://github.com/DingTalk-Real-AI/dingtalk-workspace-cli/releases/download/v1.0.74/dws-darwin-amd64.tar.gz"
      sha256 "78c61357e0b8a287a1dbc25d362480d994a622b563b875987daa410602880aa1"
    end
  end

  on_linux do
    if Hardware::CPU.arm?
      url "https://github.com/DingTalk-Real-AI/dingtalk-workspace-cli/releases/download/v1.0.74/dws-linux-arm64.tar.gz"
      sha256 "c0266a6384775d3512b114407a1238a7eb64f33bf52e9fc692dac0952df40579"
    else
      url "https://github.com/DingTalk-Real-AI/dingtalk-workspace-cli/releases/download/v1.0.74/dws-linux-amd64.tar.gz"
      sha256 "bb763cf81661c0d3e32120846bfdea4fc53de3ad2ce7ba455da28be01e9c0934"
    end
  end

  resource "skills" do
    url "https://github.com/DingTalk-Real-AI/dingtalk-workspace-cli/releases/download/v1.0.74/dws-skills.zip"
    sha256 "f032c036aa92d694bd1b881cf22eac9588e5a36a3944f16402ad83b7c904ea81"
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

    EOS
  end

  test do
    assert_match version.to_s, shell_output("#{bin}/dws version")
  end
end
