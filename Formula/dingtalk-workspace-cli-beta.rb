class DingtalkWorkspaceCliBeta < Formula
  desc "Automate DingTalk workspace tasks from the terminal (beta channel)"
  homepage "https://github.com/DingTalk-Real-AI/dingtalk-workspace-cli"
  version "1.0.75-beta.2"
  license "Apache-2.0"
  keg_only "it is the beta channel and conflicts with dingtalk-workspace-cli"

  on_macos do
    if Hardware::CPU.arm?
      url "https://github.com/DingTalk-Real-AI/dingtalk-workspace-cli/releases/download/v1.0.75-beta.2/dws-darwin-arm64.tar.gz"
      sha256 "e826a0a07fcd743c148a5676be40488fc93d51ceb9e8d8439dc6d7d2e2625794"
    else
      url "https://github.com/DingTalk-Real-AI/dingtalk-workspace-cli/releases/download/v1.0.75-beta.2/dws-darwin-amd64.tar.gz"
      sha256 "7486f557d1c282f3aabd7d8893a016f0e9f7aa4ceef764c5ac37a3e8610dba88"
    end
  end

  on_linux do
    if Hardware::CPU.arm?
      url "https://github.com/DingTalk-Real-AI/dingtalk-workspace-cli/releases/download/v1.0.75-beta.2/dws-linux-arm64.tar.gz"
      sha256 "b38d31725ab12b91d3f13f12e296353dcf0a8399f78f6042ad39af4d1c492415"
    else
      url "https://github.com/DingTalk-Real-AI/dingtalk-workspace-cli/releases/download/v1.0.75-beta.2/dws-linux-amd64.tar.gz"
      sha256 "2f55f24785a4b0bb297253fccfc4911cc8641bcd2002202249343d2dd743a0ad"
    end
  end

  resource "skills" do
    url "https://github.com/DingTalk-Real-AI/dingtalk-workspace-cli/releases/download/v1.0.75-beta.2/dws-skills.zip"
    sha256 "4a0c98635257e07ac4f20bb2b089c0759b29312de9b7350f5747d4a9cc954d6a"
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
