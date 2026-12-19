class DingtalkWorkspaceCli < Formula
  desc "Automate DingTalk workspace tasks from the terminal"
  homepage "https://github.com/DingTalk-Real-AI/dingtalk-workspace-cli"
  version "1.0.73"
  license "Apache-2.0"


  on_macos do
    if Hardware::CPU.arm?
      url "https://github.com/DingTalk-Real-AI/dingtalk-workspace-cli/releases/download/v1.0.73/dws-darwin-arm64.tar.gz"
      sha256 "82f826bef292f54b34f216a60e880234a5d794142e90d9c239b208a912d40a6d"
    else
      url "https://github.com/DingTalk-Real-AI/dingtalk-workspace-cli/releases/download/v1.0.73/dws-darwin-amd64.tar.gz"
      sha256 "fdc3c7bbe7739f5fc33975fef030daf8b558797e3c05c098331e7840ccd0f884"
    end
  end

  on_linux do
    if Hardware::CPU.arm?
      url "https://github.com/DingTalk-Real-AI/dingtalk-workspace-cli/releases/download/v1.0.73/dws-linux-arm64.tar.gz"
      sha256 "246735f0301f440e7f0539ec37f5a36da8d552a96a51bf340abf779b035b4874"
    else
      url "https://github.com/DingTalk-Real-AI/dingtalk-workspace-cli/releases/download/v1.0.73/dws-linux-amd64.tar.gz"
      sha256 "6234addaf2f46f077b3e7b1f25ec488cc0de6efa440164c72d4133b9353ec325"
    end
  end

  resource "skills" do
    url "https://github.com/DingTalk-Real-AI/dingtalk-workspace-cli/releases/download/v1.0.73/dws-skills.zip"
    sha256 "184b25afeef6f59787c6c57250744582db6ea0ea3eb520a9d0aa3f09b2ea976a"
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
