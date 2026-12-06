// Only installed for the matching 4.0.25034 GameAssembly used by this launcher.
function installProfileNickname() {
  const { base } = Process.getModuleByName('GameAssembly.dll');
  const addRow = base.add(0xf5fac0); // RUITable.blcbeeeibgg
  const remoteCheck = base.add(0x6071a0); // bbpmdcodcee.edpgnmplhkl
  const emailRow = base.add(0xfc63f6); // RUIProfilePopup.OnInvalidate
  const websiteRow = base.add(0xfc6663);
  const nicknameCheck = base.add(0x11d061c); // olpdnlejeof.mejikhebgln

  function calls(site, target) {
    return site.readU8() === 0xe8 && site.add(5 + site.add(1).readS32()).equals(target);
  }

  if (!calls(emailRow, addRow) || !calls(websiteRow, addRow) || !calls(nicknameCheck, remoteCheck)) {
    return;
  }

  const rowArgs = ['pointer', 'pointer', 'uint8', 'pointer'];
  const add = new NativeFunction(addRow, 'void', rowArgs);
  Interceptor.replace(addRow, new NativeCallback(function (table, row, refresh, method) {
    const caller = this.returnAddress;
    if (caller.equals(emailRow.add(5)) || caller.equals(websiteRow.add(5))) return;
    add(table, row, refresh, method);
  }, 'void', rowArgs));

  // Nicknames belong to the simulator. Use the game's existing format rules in its
  // edit panel, then let the original confirmation submit 3/20 to the signed-in server.
  const checkArgs = ['pointer', 'pointer', 'pointer', 'pointer', 'pointer'];
  const checkRemote = new NativeFunction(remoteCheck, 'void', checkArgs);
  const classify = new NativeFunction(base.add(0x11d0280), 'int', ['pointer', 'pointer']);
  Interceptor.replace(remoteCheck, new NativeCallback(function (client, name, success, error, method) {
    if (!this.returnAddress.equals(nicknameCheck.add(5)) || success.isNull()) {
      checkRemote(client, name, success, error, method);
      return;
    }

    // Invoke the existing IL2CPP Action<NicknameStatus> as the native checker does.
    const callback = new NativeFunction(success.add(0x18).readPointer(), 'void', ['pointer', 'int', 'pointer']);
    callback(success.add(0x40).readPointer(), classify(name, ptr(0)), success.add(0x28).readPointer());
  }, 'void', checkArgs));
}
