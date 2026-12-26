#include <algorithm>
#include <regex>
#include <string>
#include <vector>
#include "daemon/boardd/bbs++.hpp"
extern "C" {
#include <string.h>
#include "var.h"
#include "cmbbs.h"
#include "pttstruct.h"
#include "daemon/boardd/boardd.h"
}

namespace paths {

const std::regex filename_regex{"[MG]\\.\\d+\\.A(?:\\.[0-9A-F]+)?"};

bool IsValidFilename(const std::string &filename) {
  // libstdc++'s std::regex recurses for each character matched, so a long
  // name can overflow the stack. A valid name is up to FNLEN long.
  if (filename.size() > FNLEN) {
    return false;
  }
  return std::regex_match(filename, filename_regex);
}

std::string bfile(const std::string &brdname, const std::string &filename) {
  char buf[PATH_MAX];
  setbfile(buf, brdname.c_str(), filename.c_str());
  return buf;
}

std::string digest_file(const std::string &brdname, std::string filename) {
  char buf[PATH_MAX];
  setapath(buf, brdname.c_str());
  if (!filename.empty())
    filename[0] = 'M';
  return std::string(buf) + "/" GEM_DIGEST_DIR "/" + filename;
}

}  // namespace paths

namespace boards {
namespace {

#define BOARD_HIDDEN(bptr) (bptr->brdattr & (BRD_HIDE | BRD_TOP | BRD_ANONYMOUS) || \
    (bptr->level & ~(PERM_BASIC|PERM_CHAT|PERM_PAGE|PERM_POST|PERM_ACCEPTED) && \
     !(bptr->brdattr & BRD_POSTMASK)))

bool IsValidBid(bid_t bid) {
  return bid > 0 && bid <= MAX_BOARD;
}

}  // namespace

bool IsPublic(const boardheader_t *bp) {
  return bp->brdname[0] && !BOARD_HIDDEN(bp);
}

std::optional<boardheader_t *> Get(bid_t bid) {
  if (!IsValidBid(bid)) {
    return {};
  }
  return getbcache(bid);
}

std::optional<bid_t> Resolve(const std::string &name) {
  bid_t bid = getbnum(name.c_str());
  if (!IsValidBid(bid)) {
    return {};
  }
  return bid;
}

std::vector<bid_t> Children(bid_t bid) {
  auto bp = Get(bid);
  if (!bp) {
    return {};
  }
  std::vector<bid_t> bids;
  if (bp.value()->brdattr & BRD_GROUPBOARD) {
    const int type = BRD_GROUP_LL_TYPE_CLASS;
    std::vector<int> kids(board_children(bid, type, nullptr, 0));
    kids.resize(std::min<size_t>(
        kids.size(), board_children(bid, type, kids.data(), kids.size())));
    for (int kid : kids) {
      bid = kid;
      bp = Get(bid);
      if (!bp) {
        continue;  // deleted since the list was built
      }
      if (IsPublic(bp.value())) {
        bids.push_back(bid);
      }
    }
  }
  return bids;
}

}  // namespace boards
