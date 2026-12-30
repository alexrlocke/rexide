# Edit this in alexrlocke/rexide, at .github/homebrew/rexide.rb. Each release
# sets the urls and checksums and copies it to alexrlocke/homebrew-tap.
class Rexide < Formula
  desc "Fast, configurable fuzzy picker for Rex"
  homepage "https://github.com/alexrlocke/rexide"
  license "MIT"

  depends_on "bat"
  depends_on "ripgrep"

  on_macos do
    on_arm do
      url "https://github.com/alexrlocke/rexide/releases/download/v0.2.0/rexide-aarch64-macos.tar.gz"
      sha256 "0000000000000000000000000000000000000000000000000000000000000000"
    end
    on_intel do
      url "https://github.com/alexrlocke/rexide/releases/download/v0.2.0/rexide-x86_64-macos.tar.gz"
      sha256 "0000000000000000000000000000000000000000000000000000000000000000"
    end
  end

  on_linux do
    on_arm do
      url "https://github.com/alexrlocke/rexide/releases/download/v0.2.0/rexide-aarch64-linux.tar.gz"
      sha256 "0000000000000000000000000000000000000000000000000000000000000000"
    end
    on_intel do
      url "https://github.com/alexrlocke/rexide/releases/download/v0.2.0/rexide-x86_64-linux.tar.gz"
      sha256 "0000000000000000000000000000000000000000000000000000000000000000"
    end
  end

  def install
    bin.install "bin/rexide"
    # rexide setup finds the Lua files in ../share/rexide from the binary
    share.install "share/rexide"
  end

  def caveats
    <<~EOS
      To add rexide to Rex's config:
        rexide setup
        rex config reload

      The editor plugins are in:
        #{opt_share}/rexide/nvim
        #{opt_share}/rexide/vim
    EOS
  end

  test do
    assert_equal version.to_s, shell_output("#{bin}/rexide version").strip
    assert_match "share/rexide/lua", shell_output("#{bin}/rexide setup --print")
  end
end
