class DingtalkWorkspaceCli < Formula
  desc "Automate DingTalk workspace tasks from the terminal"
  homepage "https://github.com/DingTalk-Real-AI/dingtalk-workspace-cli"
  version "1.0.72"
  license "Apache-2.0"


  on_macos do
    if Hardware::CPU.arm?
      url "https://github.com/DingTalk-Real-AI/dingtalk-workspace-cli/releases/download/v1.0.72/dws-darwin-arm64.tar.gz"
      sha256 "2cbd1e8c8251f5521a2aaa2aa563be51124b164d4fcd7d5874adb54de6a5d19c"
    else
      url "https://github.com/DingTalk-Real-AI/dingtalk-workspace-cli/releases/download/v1.0.72/dws-darwin-amd64.tar.gz"
      sha256 "46897fd50561aecabd6e0bbb1a4f05bbf0d3b95f325ad91e0e503d56fbc8ee38"
    end
  end

  on_linux do
    if Hardware::CPU.arm?
      url "https://github.com/DingTalk-Real-AI/dingtalk-workspace-cli/releases/download/v1.0.72/dws-linux-arm64.tar.gz"
      sha256 "d84b37b7ddc079c108bdaf38bcf767d97881729d455bab92c4736752db9348e8"
    else
      url "https://github.com/DingTalk-Real-AI/dingtalk-workspace-cli/releases/download/v1.0.72/dws-linux-amd64.tar.gz"
      sha256 "1b28d34e5b0d5ab89c5b37d0ceef1b61182ecd3e280d4d8bd05cf018a220228e"
    end
  end

  resource "skills" do
    url "https://github.com/DingTalk-Real-AI/dingtalk-workspace-cli/releases/download/v1.0.72/dws-skills.zip"
    sha256 "bb1182b9146a15f53547aa716fa81304f4d4fdee9f50bada0789655a7d5de121"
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

    skill_dest = pkgshare/"skills/dws"
    skill_dest.mkpath
    resource("skills").stage do
      cp_r(Dir["*"], skill_dest)
    end
  end

  def caveats
    <<~EOS
      Agent Skills are bundled in #{pkgshare}/skills/dws.
      Run `dws skill setup` to install them into your Agent directories.

    EOS
  end

  test do
    assert_match version.to_s, shell_output("#{bin}/dws version")
  end
end
