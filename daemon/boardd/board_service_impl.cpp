#include <memory>
#include <string>
#include <vector>
#include <grpc++/grpc++.h>
#include "daemon/boardd/bbs++.hpp"
#include "daemon/boardd/board.grpc.pb.h"
#include "daemon/boardd/board.pb.h"
#include "daemon/boardd/evbuffer.hpp"
#include "daemon/boardd/macros.hpp"
#include "daemon/boardd/strings.hpp"
extern "C" {
#include "cmbbs.h"
#include "daemon/boardd/boardd.h"
#include "var.h"
}

using grpc::ServerContext;
using grpc::Status;
using grpc::StatusCode;

using pttbbs::api::Board;
using pttbbs::api::BoardRef;
using pttbbs::api::BoardReply;
using pttbbs::api::BoardRequest;
using pttbbs::api::BoardService;
using pttbbs::api::Content;
using pttbbs::api::ContentReply;
using pttbbs::api::ContentRequest;
using pttbbs::api::HotboardReply;
using pttbbs::api::HotboardRequest;
using pttbbs::api::ListReply;
using pttbbs::api::ListRequest;
using pttbbs::api::PartialOptions;
using pttbbs::api::Post;
using pttbbs::api::SearchFilter;
using pttbbs::api::SearchReply;
using pttbbs::api::SearchRequest;

namespace {

class BoardServiceImpl final : public pttbbs::api::BoardService::Service {
 public:
  BoardServiceImpl() {}

  Status Board(ServerContext *context, const BoardRequest *req,
               BoardReply *rep) override;

  Status List(ServerContext *context, const ListRequest *req,
              ListReply *rep) override;

  Status Hotboard(ServerContext *context, const HotboardRequest *req,
                  HotboardReply *rep) override;

  Status Content(ServerContext *context, const ContentRequest *req,
                 ContentReply *rep) override;

  Status Search(ServerContext *context, const SearchRequest *req,
                SearchReply *rep) override;

 private:
  DISABLE_COPY_AND_ASSIGN(BoardServiceImpl);
};

Status ResolveRef(const BoardRef &ref, int *bid, const boardheader_t **bp) {
  switch (ref.ref_case()) {
    case BoardRef::kBid:
      *bid = ref.bid();
      break;
    case BoardRef::kName:
      *bid = boards::Resolve(ref.name()).value_or(0);
      break;
    default:
      return Status(StatusCode::INVALID_ARGUMENT, "Unknown ref");
  }
  auto bptr = boards::Get(*bid);
  if (!bptr || !boards::IsPublic(bptr.value())) {
    return Status(StatusCode::NOT_FOUND, "No such board");
  }
  *bp = bptr.value();
  return Status::OK;
}

Board AsBoard(int bid, const boardheader_t *bp) {
  Board b;
  b.set_bid(bid);
  b.set_name(strings::b2u(bp->brdname));
  b.set_title(strings::b2u(bp->desc));
  b.set_bclass(strings::b2u(bp->bclass));
  char bm_buf[BOARD_MODERATORS_FORMAT_SIZE];
  b.set_raw_moderators(strings::b2u(board_format_moderators(bp, bm_buf, sizeof(bm_buf))));
  b.set_parent(bp->parent);
  b.set_num_users(getbrt(bid)->nuser);
  b.set_num_posts(
      records::Count<fileheader_t>(paths::bfile(bp->brdname, FN_DIR)));
  b.set_attributes(bp->brdattr);
  for (const auto &child : boards::Children(bid)) {
    b.add_children(child);
  }
  return b;
}

Status BoardServiceImpl::Board(ServerContext * /*context*/,
                               const BoardRequest *req, BoardReply *rep) {
  for (const auto &ref : req->ref()) {
    int bid;
    const boardheader_t *bp;
    RETURN_ON_FAIL(ResolveRef(ref, &bid, &bp));
    AsBoard(bid, bp).Swap(rep->add_boards());
  }
  return Status::OK;
}

// With ratings (CONFIG_RATING), boards that rate posts (BRD_SCORE) list
// (and search by) their score as their ratings, and other boards the number
// of comments, as mbbsd lists them; else the score.
bool RatingsByComments(const boardheader_t *bp) {
  return IS_ENABLED(CONFIG_RATING) && bp && !(bp->brdattr & BRD_SCORE);
}

Post AsPost(const boardheader_t *bp, size_t index, const fileheader_t &fh) {
  Post p;
  p.set_index(index);
  p.set_filename(fh.filename);
  p.set_raw_date(strings::b2u(fh.date));
  p.set_num_ratings(RatingsByComments(bp) ? fh.comments : FHDR_SCORE(&fh));
  p.set_filemode(fh.filemode);
  p.set_owner(strings::b2u(fh.owner));
  p.set_title(strings::b2u(fh.title));
  constexpr int64_t one_sec = 1000000000LL;
  p.set_modified_nsec(static_cast<int64_t>(time4_to_time(fh.modified)) * one_sec);
  return p;
}

Status BoardServiceImpl::List(ServerContext * /*context*/,
                              const ListRequest *req, ListReply *rep) {
  int bid;
  const boardheader_t *bp;
  RETURN_ON_FAIL(ResolveRef(req->ref(), &bid, &bp));
  // Posts.
  if (req->include_posts()) {
    // length comes from the client; negative used to read the whole .DIR one
    // record at a time, which ties up a thread for a long time on big boards.
    int length = req->length();
    if (length < 0 || length > BOARDD_MAX_LIST_LENGTH) {
      length = BOARDD_MAX_LIST_LENGTH;
    }
    std::vector<fileheader_t> fhs;
    size_t offset = records::Get<fileheader_t>(
        paths::bfile(bp->brdname, FN_DIR), req->offset(), length, &fhs);
    for (auto &fh : fhs) {
      mbs_safe_trim(fh.title);
      AsPost(bp, offset++, fh).Swap(rep->add_posts());
    }
  }
  // Bottoms.
  if (req->include_bottoms()) {
    // Pinned posts are referenced from boardheader_t.bottom[] and live in
    // .DIR itself.
    int32_t recs[MAX_BOTTOM_POSTS];
    int n = resolve_board_bottoms(bid, recs, NULL);
    const std::string dir = paths::bfile(bp->brdname, FN_DIR);
    for (int i = 0; i < n; i++) {
      std::vector<fileheader_t> fhs;
      size_t offset = records::Get<fileheader_t>(dir, recs[i] - 1, 1, &fhs);
      if (fhs.empty())
        continue;
      mbs_safe_trim(fhs[0].title);
      AsPost(bp, offset, fhs[0]).Swap(rep->add_bottoms());
    }
  }
  return Status::OK;
}

Status BoardServiceImpl::Hotboard(ServerContext * /*context*/,
                                  const HotboardRequest * /*req*/,
                                  HotboardReply *rep) {
  for (int i = 0; i < SHM->hotboards.num; i++) {
    int bid = SHM->hotboards.bids[i] + 1;
    auto bp = boards::Get(bid);
    if (bp && boards::IsPublic(bp.value())) {
      AsBoard(bid, bp.value()).Swap(rep->add_boards());
    }
  }
  return Status::OK;
}

int SelectType(PartialOptions::SelectType t) {
  switch (t) {
    case PartialOptions::SELECT_FULL: return SELECT_TYPE_PART;
    case PartialOptions::SELECT_HEAD: return SELECT_TYPE_HEAD;
    case PartialOptions::SELECT_TAIL: return SELECT_TYPE_TAIL;
    case PartialOptions::SELECT_PART: return SELECT_TYPE_PART;
    default: return SELECT_TYPE_PART;
  }
}

Status SelectStatus(int code) {
  switch (code) {
    case SELECT_OK:
      return Status::OK;
    case SELECT_ENOTFOUND:
      return Status(StatusCode::NOT_FOUND, "file not found");
    case SELECT_ECHANGED:
      return Status(StatusCode::NOT_FOUND, "file changed");
    default:
      return Status(StatusCode::INTERNAL, "select_article failed");
  }
}

Status DoSelect(const std::string &fn, const std::string &consistency_token,
                const PartialOptions &popt, Content *content) {
  select_spec_t spec;
  spec.type = SelectType(popt.select_type());
  spec.cachekey_len = consistency_token.size();
  spec.cachekey = spec.cachekey_len ? consistency_token.c_str() : nullptr;
  if (popt.select_type() == PartialOptions::SELECT_FULL) {
    spec.offset = 0;
    spec.maxlen = -1;
  } else {
    spec.offset = popt.offset();
    spec.maxlen = popt.max_length();
  }
  spec.filename = fn.c_str();

  select_result_t result;
  Evbuffer buf;
  RETURN_ON_FAIL(SelectStatus(select_article(buf.GetBuffer(), &result, &spec)));
  if (!buf.ConvertUTF8())
    return Status(StatusCode::INTERNAL, "convert utf8 failed");

  content->mutable_content()->assign(buf.StringView());
  content->set_consistency_token(result.cachekey);
  content->set_offset(result.sel_offset);
  content->set_length(result.sel_size);
  content->set_total_length(result.size);
  return Status::OK;
}

Status BoardServiceImpl::Content(ServerContext * /*context*/,
                                 const ContentRequest *req, ContentReply *rep) {
  if (!paths::IsValidFilename(req->filename())) {
    return Status(StatusCode::NOT_FOUND, "invalid filename");
  }
  int bid;
  const boardheader_t *bp;
  RETURN_ON_FAIL(ResolveRef(req->board_ref(), &bid, &bp));
  std::string fn = paths::bfile(bp->brdname, req->filename());
  // Not on the board: maybe collected into the board digest.
  if (access(fn.c_str(), F_OK) != 0)
    fn = paths::digest_file(bp->brdname, req->filename());
  RETURN_ON_FAIL(DoSelect(fn,
                          req->consistency_token(), req->partial_options(),
                          rep->mutable_content()));
  return Status::OK;
}

void SetPredicateKeyword(fileheader_predicate_t *pred,
                         const std::string &utf8_str) {
  strlcpy(pred->keyword, strings::u2b(utf8_str).c_str(), sizeof(pred->keyword));
}

Status SetPredicate(const SearchFilter &filter, const boardheader_t *bp,
                    fileheader_predicate_t *pred) {
  memset(pred, 0, sizeof(*pred));
  switch (filter.type()) {
    case SearchFilter::TYPE_EXACT_TITLE:
      pred->mode = RS_TITLE;
      SetPredicateKeyword(pred, filter.string_data());
      break;

    case SearchFilter::TYPE_TITLE:
      pred->mode = RS_KEYWORD;
      SetPredicateKeyword(pred, filter.string_data());
      break;

    case SearchFilter::TYPE_AUTHOR:
      pred->mode = RS_AUTHOR;
      SetPredicateKeyword(pred, filter.string_data());
      break;

    case SearchFilter::TYPE_RATING:
      if (RatingsByComments(bp)) {
        pred->mode = RS_COMMENTS;
        pred->comments = filter.number_data();
        pred->score = pred->comments;
        SetPredicateKeyword(pred, std::to_string(pred->comments));
      } else {
        pred->mode = RS_SCORE;
        pred->score = filter.number_data();
        SetPredicateKeyword(pred, std::to_string(pred->score));
      }
      break;

    case SearchFilter::TYPE_MONEY:
      pred->mode = RS_MONEY;
      pred->money = filter.number_data();
      SetPredicateKeyword(pred, std::to_string(pred->money) + "M");
      break;

    case SearchFilter::TYPE_MARK:
      pred->mode = RS_MARK;
      break;

    case SearchFilter::TYPE_SOLVED:
      pred->mode = RS_SOLVED;
      break;

    case SearchFilter::TYPE_COMMENTS:
      pred->mode = RS_COMMENTS;
      pred->comments = filter.number_data();
      pred->score = pred->comments;
      SetPredicateKeyword(pred, std::to_string(pred->comments));
      break;

    default:
      return Status(StatusCode::UNIMPLEMENTED, "Unimplemented");
  }
  return Status::OK;
}

Status BoardServiceImpl::Search(ServerContext * /*context*/,
                                const SearchRequest *req, SearchReply *rep) {
  int bid;
  const boardheader_t *bp;
  RETURN_ON_FAIL(ResolveRef(req->ref(), &bid, &bp));

  if (req->filter().empty()) {
    return Status(StatusCode::INVALID_ARGUMENT, "No search filters specified.");
  }
  if (req->filter().size() > MAX_SEARCH_PREDICATES) {
    return Status(StatusCode::INVALID_ARGUMENT, "Too many search filters.");
  }

  fileheader_predicate_t preds[MAX_SEARCH_PREDICATES];
  int num_preds = 0;
  for (const auto &filter : req->filter()) {
    RETURN_ON_FAIL(SetPredicate(filter, bp, &preds[num_preds++]));
  }

  std::string dir_path = paths::bfile(bp->brdname, FN_DIR);

  // length comes from the client and sizes indices below. A page holds no
  // more posts than the board has, so bound it by the record count.
  int limit = req->length();
  if (limit < 0) {
    limit = 0;
  }
  if (limit > BOARDD_MAX_LIST_LENGTH) {
    limit = BOARDD_MAX_LIST_LENGTH;
  }
  const size_t num_records = records::Count<fileheader_t>(dir_path);
  if (static_cast<size_t>(limit) > num_records) {
    limit = static_cast<int>(num_records);
  }

  int total_posts = 0;
  std::vector<int32_t> indices(limit);

  int loaded = search_predicates_window(
      dir_path.c_str(), bid,
      preds, num_preds,
      req->offset(), limit,
      limit > 0 ? indices.data() : nullptr, &total_posts,
      SEARCH_SRC_BOARDD_WEB);
  if (loaded < 0) {
    return Status(StatusCode::UNKNOWN, "Search failed");
  }

  rep->set_total_posts(total_posts);

  if (loaded > 0) {
    int fd = -1;
    for (int i = 0; i < loaded; i++) {
      int32_t recno = indices[i];
      if (recno <= 0)
        continue;
      fileheader_t fh;
      if (get_fileheader_keep(dir_path.c_str(), &fh, recno, &fd) <= 0)
        continue;
      if (!fh.filename[0] || !is_valid_fileheader(&fh))
        continue;
      mbs_safe_trim(fh.title);
      AsPost(bp, recno - 1, fh).Swap(rep->add_posts());
    }
    if (fd != -1) {
      close(fd);
    }
  }

  return Status::OK;
}

}  // namespace

std::unique_ptr<BoardService::Service> CreateBoardService() {
  return std::unique_ptr<BoardService::Service>(new BoardServiceImpl());
}

void start_grpc_server(const char *host, unsigned short port,
                       int max_threads) {
  auto service = CreateBoardService();
  auto address = std::string(host) + ":" + std::to_string(port);

  grpc::ServerBuilder builder;
  builder.AddListeningPort(address, grpc::InsecureServerCredentials());
  builder.RegisterService(service.get());
  grpc::ResourceQuota quota("boardd");
  if (max_threads > 0) {
    quota.SetMaxThreads(max_threads);
    builder.SetResourceQuota(quota);
  }

  std::unique_ptr<grpc::Server> server(builder.BuildAndStart());
  std::cerr << "Serving at " << address << std::endl;
  server->Wait();
}
