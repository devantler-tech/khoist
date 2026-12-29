# The agreement covers only the single Buoy output. All probes must reach their endpoints.
def denials:
  [("/catalog", "/negotiations", "/data") as $path |
   $path + "/" + ("missing", "signature", "issuer", "audience", "participant", "expiry", "unauthorized")]
  + ["/negotiations/unmapped-offer", "/data/before-transfer", "/data/wrong-agreement", "/data/after-completion",
     "/catalog/oversized", "/negotiations/replay", "/negotiations/out-of-order", "/negotiations/wrong-participant"];

length == 1 and (.[0] |
  .inputSha256 == $digest and
  .binding == {offer:"urn:example:buoy-offer", asset:"urn:example:edc-buoy", definition:"buoy-v2",
               accessPolicy:"buoy-access", contractPolicy:"buoy-contract", action:"http://www.w3.org/ns/odrl/2/use"} and
  .agreement == "FINALIZED" and .transfer == "HttpData-PULL" and .state == "COMPLETED" and
  .bytes == 41 and .contentSha256 == "53c2eeed8674c0adec4cbdb6014e862999822f57ce6ffb7e7f66d7cebb7e78e8" and
  (.denied | sort) == (denials | sort))
